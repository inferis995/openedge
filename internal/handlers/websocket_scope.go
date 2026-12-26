package handlers

import (
	"context"
	"encoding/json"
	"log"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// wsRecheckEvery is how often an open connection looks again at who opened
// it. A request is checked when it arrives; a connection stays open for days.
// Variable only for the tests.
var wsRecheckEvery = 30 * time.Second

// guardFeed keeps a connection to what its account may see for as long as it
// is open: it ends when the session is retired (a password change, a deleted
// user) or the account's limits begin or end, and an account limited to some
// sites or areas gets the messages about its own tags only.
func guardFeed(ctx context.Context, cancel context.CancelFunc, c *gin.Context, feed <-chan *redis.Message) (<-chan *redis.Message, error) {
	f := &feedLimits{plant: plantscope.From(c), signedIn: middleware.SessionFollower(c), reload: plantscope.Reloader(c)}
	if f.plant.Limited() {
		tags, err := f.plant.TagIDs(ctx)
		if err != nil {
			return nil, err
		}
		f.tags.Store(&tags)
	}
	bg.Go("websocket session", func() {
		t := time.NewTicker(wsRecheckEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !f.stillStand(ctx) {
					cancel() // the page connects again, if it may
					return
				}
			}
		}
	})
	if !f.plant.Limited() {
		return feed, nil
	}
	out := make(chan *redis.Message)
	bg.Go("websocket plant scope", func() {
		defer close(out)
		f.filter(ctx, feed, out)
	})
	return out, nil
}

// feedLimits is what one open connection may see.
type feedLimits struct {
	plant    *plantscope.Scope
	signedIn func(context.Context) bool
	reload   func(context.Context) (*plantscope.Scope, error)
	tags     atomic.Pointer[map[int]bool] // of a limited account
}

// stillStand looks again at the session and at the limits, and takes the tags
// as they are now. false ends the connection.
func (f *feedLimits) stillStand(ctx context.Context) bool {
	if !f.signedIn(ctx) {
		return false
	}
	now, err := f.reload(ctx)
	if err == nil && now.Limited() != f.plant.Limited() {
		return false
	}
	if err == nil && now.Limited() {
		var tags map[int]bool
		if tags, err = now.TagIDs(ctx); err == nil {
			f.tags.Store(&tags)
		}
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("[WS] the limits of an open connection were not read again: %v", err)
	}
	return true
}

// filter passes on the messages about the account's tags.
func (f *feedLimits) filter(ctx context.Context, in <-chan *redis.Message, out chan<- *redis.Message) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-in:
			if !ok {
				return
			}
			if !aboutOneOf(msg.Payload, *f.tags.Load()) {
				continue
			}
			select {
			case out <- msg:
			case <-ctx.Done():
				return
			}
		}
	}
}

// aboutOneOf reports whether a message is about one of the tags. One that
// names no tag — a change to a production order — is the organization's.
func aboutOneOf(payload string, tags map[int]bool) bool {
	var m struct {
		TagID *int `json:"tag_id"`
	}
	if err := json.Unmarshal([]byte(payload), &m); err != nil {
		return false
	}
	return m.TagID == nil || tags[*m.TagID]
}
