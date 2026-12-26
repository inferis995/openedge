package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"log"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
)

// monitor keeps in knx_group_seen every group address seen on the bus, with
// the bytes of the last telegram, who sent it and how many there were. It is
// how addresses missing from the ETS export are found, and how one checks that
// a device sends what the project says.
type monitor struct {
	db      *sql.DB
	gateway int

	mu      sync.Mutex
	pending map[knx.GroupAddress]*seen
}

type seen struct {
	last  knx.Telegram
	raw   sql.NullString // the bytes of the last value: a read has none
	small bool           // it is one of up to six bits
	count int64
	at    time.Time
}

func newMonitor(db *sql.DB, gateway int) *monitor {
	return &monitor{db: db, gateway: gateway, pending: map[knx.GroupAddress]*seen{}}
}

func (m *monitor) seen(t *knx.Telegram) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.pending[t.Dst]
	if s == nil {
		s = &seen{}
		m.pending[t.Dst] = s
	}
	s.last, s.at = *t, time.Now()
	s.count++
	if v := t.Payload; t.APCI != knx.APCIRead {
		if v.Small {
			v.Data = []byte{v.Bits}
		}
		s.raw, s.small = sql.NullString{String: hex.EncodeToString(v.Data), Valid: true}, v.Small
	}
}

// run writes what was seen every 10 seconds: a row for each address, not one
// for each telegram.
func (m *monitor) run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		bg.Guard("the bus monitor", func() {
			if err := m.flush(); err != nil {
				log.Printf("the bus monitor: %v", err)
			}
		})
	}
}

func (m *monitor) flush() error {
	m.mu.Lock()
	batch := m.pending
	m.pending = map[knx.GroupAddress]*seen{}
	m.mu.Unlock()
	if len(batch) == 0 || m.db == nil {
		return nil
	}
	var addresses, services, sources, times []string
	var values []sql.NullString
	var small []bool
	var counts []int64
	for ga, s := range batch {
		addresses, services, sources = append(addresses, ga.String()), append(services, s.last.ServiceName()), append(sources, s.last.Src.String())
		values, small = append(values, s.raw), append(small, s.small)
		counts, times = append(counts, s.count), append(times, s.at.Format(time.RFC3339Nano))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := m.db.ExecContext(ctx, `
		INSERT INTO knx_group_seen (gateway_id, address, last_raw, small, last_service, last_source, telegrams, last_seen)
		SELECT $1, * FROM unnest($2::text[], $3::text[], $4::boolean[], $5::text[], $6::text[], $7::bigint[], $8::timestamptz[])
		ON CONFLICT (gateway_id, address) DO UPDATE SET
			last_raw = COALESCE(EXCLUDED.last_raw, knx_group_seen.last_raw),
			small = CASE WHEN EXCLUDED.last_raw IS NULL THEN knx_group_seen.small ELSE EXCLUDED.small END,
			last_service = EXCLUDED.last_service, last_source = EXCLUDED.last_source,
			telegrams = knx_group_seen.telegrams + EXCLUDED.telegrams, last_seen = EXCLUDED.last_seen`,
		m.gateway, pq.Array(addresses), pq.Array(values), pq.Array(small), pq.Array(services), pq.Array(sources), pq.Array(counts), pq.Array(times))
	return err
}
