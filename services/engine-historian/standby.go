package main

import (
	"context"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
)

// A pair of servers (docs/deploy, internal/cluster): each has its own broker
// and its own Redis, and the gateways are on the active one. What the
// standby's broker keeps is from when it was active itself, months ago maybe:
// the values retained there are not taken, and a gateway that is offline there
// is not offline. When it takes over, what was stored meanwhile is in the
// database and not in its Redis.

const roleEvery = 5 * time.Second

// followRole keeps s.standby. The first answer is waited for, a moment.
func (s *HistorianService) followRole(ctx context.Context) {
	node := cluster.FromEnv(s.db)
	if !node.Enabled() {
		return
	}
	s.standby.Store(true) // until it is known
	known := s.askRole(ctx, node, false)
	go func() {
		t := time.NewTicker(roleEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				known = s.askRole(ctx, node, known)
			}
		}
	}()
}

// askRole asks which server is active. Without an answer the role stays what
// it was. known says whether there has been one, before and after.
func (s *HistorianService) askRole(ctx context.Context, node *cluster.Node, known bool) bool {
	ctx, cancel := context.WithTimeout(ctx, roleEvery)
	defer cancel()
	role, err := node.Observe(ctx)
	if err != nil {
		return known
	}
	s.setStandby(role == cluster.Standby, known)
	return true
}

func (s *HistorianService) setStandby(standby, known bool) {
	if s.standby.Swap(standby) == standby || standby {
		return
	}
	log.Println("[HISTORIAN] this server is the active one: it stores the values")
	s.base.doubt()
	now := time.Now().UnixMilli()
	for _, m := range s.links.wake() {
		if known {
			m.At = now // it was the standby: what it was told is not about then
		}
		s.later(func() { s.gatewayMessage(m, &ticket{ack: func() {}}) })
	}
	s.changed.add(0)
}
