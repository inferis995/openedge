package uns

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// Directory answers, in memory, which tag a value topic belongs to.
//
// A value names its tag by id in the payload; the broker confines a login to
// its organization's tree. Neither alone says the value is the tag's: a login
// of one organization could publish another organization's tag id under its
// own tree. So a value counts only when its topic is the tag's own topic —
// the one this package computes from the database.
//
// An organization's tags are loaded in one query the first time one of its
// values arrives, kept for TTL, then reloaded in the background while the old
// map keeps serving. A topic that does not match reloads the organization at
// most every MissRetry: a tag just created or just moved is found within
// that, a stray topic costs a query at most that often.
type Directory struct {
	DB        *sql.DB
	TTL       time.Duration
	MissRetry time.Duration
	// Changed, if set, is told of an organization with a tag whose history was
	// switched on or off since it was last read. It must not call back.
	Changed func(orgID int)
	// Vacated, if set, is told of a topic its tag does not live on any more.
	// It must not call back.
	Vacated func(topic string)

	mu   sync.Mutex
	orgs map[int]*orgTags
}

type orgTags struct {
	mu         sync.Mutex
	loaded     time.Time
	refreshing bool
	// asked counts the Invalidate: a load that began before one is of before
	// the change it was told about.
	asked   uint64
	byID    map[int]*Tag
	byTopic map[string]*Tag
	err     error
}

// NewDirectory builds a directory over db.
func NewDirectory(db *sql.DB) *Directory {
	return &Directory{DB: db, TTL: time.Minute, MissRetry: 2 * time.Second, orgs: map[int]*orgTags{}}
}

// Check returns the tag a value on topic is for, when the topic is that
// tag's own.
func (d *Directory) Check(tagID int, topic string) (*Tag, bool) {
	org, ok := topics.OrgOf(topic)
	if !ok || tagID <= 0 {
		return nil, false
	}
	t, _ := d.lookup(org, tagID, func(t *Tag) bool { return t.Topic == topic })
	return t, t != nil
}

// Owner is the tag a value on topic is for when the tag may not live there
// any more, or not yet as far as this map knows: a value that waited on a
// device or in a queue while its tag was renamed is still that tag's. What is
// checked is what the broker does, that the topic is the tag's
// organization's.
//
// Nil without an error is a value to be refused; an error says the database
// could not be asked, and the value is to be kept and asked about again.
func (d *Directory) Owner(tagID int, topic string) (*Tag, error) {
	org, ok := topics.OrgOf(topic)
	if !ok || tagID <= 0 {
		return nil, nil
	}
	return d.lookup(org, tagID, func(*Tag) bool { return true })
}

// ByTopic returns the tag whose value topic is topic.
func (d *Directory) ByTopic(topic string) (*Tag, bool) {
	org, ok := topics.OrgOf(topic)
	if !ok {
		return nil, false
	}
	t, _ := d.lookupWith(org, func(o *orgTags) *Tag { return o.byTopic[topic] }, func(*Tag) bool { return true }, nil)
	return t, t != nil
}

// Tag returns a tag of an organization by id.
func (d *Directory) Tag(orgID, tagID int) (*Tag, bool) {
	t, _ := d.lookup(orgID, tagID, func(*Tag) bool { return true })
	return t, t != nil
}

// Org returns every tag of an organization, placed, by id (a copy): what the
// namespace explorer browses and a Sparkplug command is resolved against.
// Loaded the first time, then refreshed in the background like the lookups.
func (d *Directory) Org(orgID int) []Tag {
	out, _ := d.Tags(orgID)
	return out
}

// Tags is Org that says when the tags are not known, for the database could
// not be asked: nothing, or no tags, are not the same to every caller.
func (d *Directory) Tags(orgID int) ([]Tag, error) {
	return d.list(orgID, func(*Tag) bool { return true })
}

// Gateway returns the tags of one gateway of an organization, none when it is
// not of that organization.
func (d *Directory) Gateway(orgID, gatewayID int) ([]Tag, error) {
	return d.list(orgID, func(t *Tag) bool { return t.GatewayID == gatewayID })
}

func (d *Directory) list(orgID int, want func(*Tag) bool) ([]Tag, error) {
	var out []Tag
	_, err := d.lookupWith(orgID, func(o *orgTags) *Tag {
		if o.byID == nil {
			return nil
		}
		out = nil
		for _, t := range o.byID {
			if want(t) {
				out = append(out, *t)
			}
		}
		return &Tag{}
	}, func(*Tag) bool { return true }, nil)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, err
}

// Invalidate makes the next lookup of the organization (all, for 0) reload.
func (d *Directory) Invalidate(orgID int) {
	d.mu.Lock()
	var orgs []*orgTags
	for id, o := range d.orgs {
		if orgID == 0 || id == orgID {
			orgs = append(orgs, o)
		}
	}
	d.mu.Unlock()
	// Not thrown away: what was there says which topics are left behind.
	for _, o := range orgs {
		o.mu.Lock()
		o.loaded = time.Time{}
		o.asked++
		o.mu.Unlock()
	}
}

func (d *Directory) lookup(org, tagID int, good func(*Tag) bool) (*Tag, error) {
	return d.lookupWith(org, func(o *orgTags) *Tag { return o.byID[tagID] }, good,
		func() (bool, error) { return d.exists(org, tagID) })
}

// exists says whether a tag of the organization has this id in the
// database: one indexed query, what a value naming a tag the map does not
// have costs before it is refused.
func (d *Directory) exists(org, tagID int) (bool, error) {
	if d.DB == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var one int
	err := d.DB.QueryRowContext(ctx, `
		SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2`, tagID, org).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// lookupWith finds a tag in the organization's map, reloading it when the
// tag is not there or not as asked: at most every MissRetry in general, and
// at once when known says the tag exists in the database. A tag just created
// (400 of them, imported from a controller) must not have its first values
// refused for the seconds after the last load — a value that changes rarely
// would not come again. A value for a tag that does not exist costs one
// indexed query, never a reload.
//
// The error is not nil only for a tag that was not found and could not be
// looked for.
func (d *Directory) lookupWith(org int, find func(*orgTags) *Tag, good func(*Tag) bool, known func() (bool, error)) (*Tag, error) {
	d.mu.Lock()
	if d.orgs == nil {
		d.orgs = map[int]*orgTags{}
	}
	o := d.orgs[org]
	if o == nil {
		o = &orgTags{}
		d.orgs[org] = o
	}
	d.mu.Unlock()

	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	switch {
	case o.loaded.IsZero():
		d.loadLocked(o, org)
	case now.Sub(o.loaded) > d.TTL && !o.refreshing:
		o.refreshing = true
		asked := o.asked
		go func() {
			var m map[int]*Tag
			err := errors.New("the tag directory could not be read")
			bg.Guard("tag directory", func() { m, err = d.load(org) })
			d.refreshed(o, org, asked, m, err)
		}()
	}
	t := find(o)
	if (t == nil || !good(t)) && now.Sub(o.loaded) > d.MissRetry && !o.refreshing {
		d.loadLocked(o, org)
		t = find(o)
	}
	if t == nil && o.err == nil && known != nil {
		there, err := known()
		if err != nil {
			return nil, err
		}
		if there {
			d.loadLocked(o, org)
			t = find(o)
		}
	}
	if t == nil || !good(t) {
		return nil, o.err
	}
	return t, nil
}

// refreshed ends a reload in the background that began when o had been asked for
// this many.
func (d *Directory) refreshed(o *orgTags, org int, asked uint64, m map[int]*Tag, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.refreshing = false
	if o.asked == asked {
		d.applyLocked(o, org, m, err)
	}
}

func (d *Directory) loadLocked(o *orgTags, org int) {
	m, err := d.load(org)
	d.applyLocked(o, org, m, err)
}

// applyLocked installs a load; a failed one keeps the map it had.
func (d *Directory) applyLocked(o *orgTags, org int, m map[int]*Tag, err error) {
	o.loaded = time.Now()
	o.err = err
	if err != nil {
		return
	}
	switched := false
	before := o.byTopic
	byTopic := make(map[string]*Tag, len(m))
	for id, t := range m {
		byTopic[t.Topic] = t
		was := o.byID[id]
		switched = switched || was != nil && was.Historize != t.Historize
	}
	o.byID, o.byTopic = m, byTopic
	if d.Vacated != nil {
		for topic := range before {
			if byTopic[topic] == nil {
				d.Vacated(topic)
			}
		}
	}
	if switched && d.Changed != nil {
		d.Changed(org)
	}
}

func (d *Directory) load(org int) (map[int]*Tag, error) {
	if d.DB == nil {
		return map[int]*Tag{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tags, err := ResolveOrg(ctx, d.DB, org)
	if err != nil {
		return nil, err
	}
	m := make(map[int]*Tag, len(tags))
	for i := range tags {
		m[tags[i].ID] = &tags[i]
	}
	return m, nil
}
