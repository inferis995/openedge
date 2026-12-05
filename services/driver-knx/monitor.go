package main

import (
	"context"
	"encoding/hex"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/knx"
)

// The bus monitor: every group address seen on the bus, with the last
// telegram's bytes, who sent it and how often, in knx_group_seen. It is how
// addresses not in the ETS export are found, and how one checks that a
// device really sends what the project says.

type seenEntry struct {
	raw     string
	small   bool
	service string
	src     string
	count   int
	last    time.Time
}

type busMonitor struct {
	d       *Driver
	mu      sync.Mutex
	pending map[knx.GroupAddress]*seenEntry
}

func newBusMonitor(d *Driver) *busMonitor {
	return &busMonitor{d: d, pending: map[knx.GroupAddress]*seenEntry{}}
}

func (m *busMonitor) seen(t *knx.Telegram) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.pending[t.Dst]
	if e == nil {
		e = &seenEntry{}
		m.pending[t.Dst] = e
	}
	e.count++
	e.last = time.Now()
	e.service = t.ServiceName()
	e.src = t.Src.String()
	if t.APCI != knx.APCIRead {
		e.small = t.Payload.Small
		if t.Payload.Small {
			e.raw = hex.EncodeToString([]byte{t.Payload.Bits})
		} else {
			e.raw = hex.EncodeToString(t.Payload.Data)
		}
	}
}

// run writes what was seen every 10 seconds: one row per address, not one
// per telegram.
func (m *busMonitor) run(stop chan struct{}) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			m.flush()
			return
		case <-t.C:
			m.flush()
		}
	}
}

func (m *busMonitor) flush() {
	m.mu.Lock()
	batch := m.pending
	m.pending = map[knx.GroupAddress]*seenEntry{}
	m.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for ga, e := range batch {
		var raw interface{}
		if e.raw != "" {
			raw = e.raw
		}
		if _, err := m.d.database.ExecContext(ctx, `
			INSERT INTO knx_group_seen (gateway_id, address, last_raw, small, last_service, last_source, telegrams, last_seen)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (gateway_id, address) DO UPDATE SET
				last_raw = COALESCE(EXCLUDED.last_raw, knx_group_seen.last_raw),
				small = CASE WHEN EXCLUDED.last_raw IS NULL THEN knx_group_seen.small ELSE EXCLUDED.small END,
				last_service = EXCLUDED.last_service, last_source = EXCLUDED.last_source,
				telegrams = knx_group_seen.telegrams + EXCLUDED.telegrams, last_seen = EXCLUDED.last_seen`,
			m.d.gatewayID, ga.String(), raw, e.small, e.service, e.src, e.count, e.last); err != nil {
			log.Printf("%s bus monitor: %v", logPrefix, err)
			return
		}
	}
}
