package main

import (
	"context"
	"database/sql"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/naming"
)

// tagOwner is who a tag belongs to: its organization, and the path of
// slugged names its values are published under.
type tagOwner struct {
	org     int
	path    string // org/site/area/gateway/alias, slugged
	loaded  time.Time
	expires time.Time
	missing bool
}

// tagOwners checks that a value published on data/{org}/{site}/{area}/
// {gateway}/{alias} is for a tag of that gateway. The payload names the tag
// by id, and the broker only confines a login to its organization's topics:
// without the check, a login of one organization could publish another
// organization's tag id on its own topic and change what that
// organization's screens show (and route it to that organization's live
// channel, since the payload also names the organization).
type tagOwners struct {
	db  *sql.DB
	ttl time.Duration
	mu  sync.RWMutex
	m   map[int]tagOwner
}

func newTagOwners(db *sql.DB) *tagOwners {
	return &tagOwners{db: db, ttl: time.Minute, m: map[int]tagOwner{}}
}

// check returns the tag's organization when the topic is the tag's own.
func (o *tagOwners) check(tagID int, topic string) (int, bool) {
	parts := strings.Split(topic, "/")
	if len(parts) != 6 || parts[0] != "data" {
		return 0, false
	}
	path := naming.Slug(parts[1]) + "/" + naming.Slug(parts[2]) + "/" + naming.Slug(parts[3]) + "/" +
		naming.Slug(parts[4]) + "/" + naming.Slug(parts[5])
	owner, ok := o.lookup(tagID, false)
	if ok && (owner.missing || owner.path != path) && time.Since(owner.loaded) > 5*time.Second {
		// Renamed (or created) since it was read: read it again, once.
		owner, ok = o.lookup(tagID, true)
	}
	if !ok || owner.missing || owner.path != path {
		return 0, false
	}
	return owner.org, true
}

func (o *tagOwners) lookup(tagID int, fresh bool) (tagOwner, bool) {
	o.mu.RLock()
	owner, ok := o.m[tagID]
	o.mu.RUnlock()
	if ok && !fresh && time.Now().Before(owner.expires) {
		return owner, true
	}
	if o.db == nil {
		return tagOwner{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var org int
	var on, sn, an, gn, alias string
	err := o.db.QueryRowContext(ctx, `
		SELECT s.org_id, o.name, s.name, a.name, g.name, t.alias
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id JOIN organizations o ON o.id = s.org_id
		WHERE t.id = $1`, tagID).Scan(&org, &on, &sn, &an, &gn, &alias)
	owner = tagOwner{loaded: time.Now(), expires: time.Now().Add(o.ttl)}
	switch {
	case err == sql.ErrNoRows:
		owner.missing = true
	case err != nil:
		return tagOwner{}, false // the database unreachable: not cached
	default:
		owner.org = org
		owner.path = naming.Slug(on) + "/" + naming.Slug(sn) + "/" + naming.Slug(an) + "/" + naming.Slug(gn) + "/" + naming.Slug(alias)
	}
	o.mu.Lock()
	o.m[tagID] = owner
	o.mu.Unlock()
	return owner, true
}

// realtimeShards handles live values on several goroutines, one tag always
// on the same one, so its values keep their order. The broker hands them
// over one at a time, and each costs a few Redis round trips.
type realtimeShards struct {
	chans []chan func()
}

func newRealtimeShards(n, queue int) *realtimeShards {
	s := &realtimeShards{chans: make([]chan func(), n)}
	for i := range s.chans {
		s.chans[i] = make(chan func(), queue)
		go func(ch chan func()) {
			for f := range ch {
				f()
			}
		}(s.chans[i])
	}
	return s
}

func (s *realtimeShards) run(key string, f func()) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	s.chans[h.Sum32()%uint32(len(s.chans))] <- f
}
