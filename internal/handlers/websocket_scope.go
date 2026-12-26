package handlers

import (
	"context"
	"log"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// feedLimits is what one open connection may see: an account limited to some
// sites or areas gets the values and the events of its own tags only.
type feedLimits struct {
	plant    *plantscope.Scope
	signedIn func(context.Context) bool
	reload   func(context.Context) (*plantscope.Scope, error)
	tags     atomic.Pointer[map[int]bool] // of a limited account
}

func limitsOf(ctx context.Context, c *gin.Context) (*feedLimits, error) {
	f := &feedLimits{plant: plantscope.From(c), signedIn: middleware.SessionFollower(c), reload: plantscope.Reloader(c)}
	if f.plant.Limited() {
		tags, err := f.plant.TagIDs(ctx)
		if err != nil {
			return nil, err
		}
		f.tags.Store(&tags)
	}
	return f, nil
}

// see says whether a tag is among those the account may see; nil sees all.
func (f *feedLimits) see(tag int) bool {
	return f == nil || !f.plant.Limited() || (*f.tags.Load())[tag]
}

// follow keeps a connection to what its account may see for as long as it is
// open: it ends when the session is retired (a password change, a deleted
// user) or the account's limits begin or end. A request is checked when it
// arrives, a connection stays open for days: it is looked at again every so
// often.
func (f *feedLimits) follow(ctx context.Context, end context.CancelFunc, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !f.stillStand(ctx) {
				end() // the page connects again, if it may
				return
			}
		}
	}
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
