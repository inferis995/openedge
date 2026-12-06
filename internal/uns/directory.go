package uns

import (
	"context"
	"database/sql"
	"sync"
	"time"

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

	mu   sync.Mutex
	orgs map[int]*orgTags
}

type orgTags struct {
	mu         sync.Mutex
	loaded     time.Time
	refreshing bool
	byID       map[int]*Tag
	byTopic    map[string]*Tag
	err        error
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
	t, ok := d.lookup(org, tagID, func(t *Tag) bool { return t.Topic == topic })
	return t, ok
}

// ByTopic returns the tag whose value topic is topic.
func (d *Directory) ByTopic(topic string) (*Tag, bool) {
	org, ok := topics.OrgOf(topic)
	if !ok {
		return nil, false
	}
	var found *Tag
	_, ok = d.lookupWith(org, func(o *orgTags) *Tag {
		found = o.byTopic[topic]
		return found
	}, func(*Tag) bool { return true })
	return found, ok && found != nil
}

// Tag returns a tag of an organization by id.
func (d *Directory) Tag(orgID, tagID int) (*Tag, bool) {
	return d.lookup(orgID, tagID, func(*Tag) bool { return true })
}

// Invalidate makes the next lookup of the organization (all, for 0) reload.
func (d *Directory) Invalidate(orgID int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if orgID == 0 {
		d.orgs = map[int]*orgTags{}
		return
	}
	delete(d.orgs, orgID)
}

func (d *Directory) lookup(org, tagID int, good func(*Tag) bool) (*Tag, bool) {
	return d.lookupWith(org, func(o *orgTags) *Tag { return o.byID[tagID] }, good)
}

func (d *Directory) lookupWith(org int, find func(*orgTags) *Tag, good func(*Tag) bool) (*Tag, bool) {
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
		go func() {
			m, err := d.load(org)
			o.mu.Lock()
			defer o.mu.Unlock()
			o.apply(m, err)
			o.refreshing = false
		}()
	}
	t := find(o)
	if (t == nil || !good(t)) && now.Sub(o.loaded) > d.MissRetry && !o.refreshing {
		d.loadLocked(o, org)
		t = find(o)
	}
	if t == nil || !good(t) {
		return nil, false
	}
	return t, true
}

func (d *Directory) loadLocked(o *orgTags, org int) {
	m, err := d.load(org)
	o.apply(m, err)
}

// apply installs a load; a failed one keeps the map it had.
func (o *orgTags) apply(m map[int]*Tag, err error) {
	o.loaded = time.Now()
	o.err = err
	if err == nil {
		o.byID = m
		o.byTopic = make(map[string]*Tag, len(m))
		for _, t := range m {
			o.byTopic[t.Topic] = t
		}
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
