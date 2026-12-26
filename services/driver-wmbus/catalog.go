package main

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

// The catalog: every meter heard is in wmbus_meters, with what it sends,
// for the people who look for theirs, enter its key and make tags of it. A
// meter is stored when it is first heard and when it starts or stops being
// readable, otherwise not more often than saveEvery.
const (
	saveEvery   = 30 * time.Second
	saveTimeout = 30 * time.Second
)

type row struct {
	telegram *wmbus.Telegram // the last one, without its records
	rssi     int
	err      string
	records  []mbus.Record // of all its telegrams
	heard    time.Time
	count    int64 // of the telegrams not stored yet

	saved    time.Time
	savedErr string
	wanted   bool // it has tags or a key
}

// take puts a telegram in the row. The records are put together by their
// headers: one meter sends its counters now, and its identity another time.
func (r *row) take(t *wmbus.Telegram, rssi int, err error, now time.Time) {
	r.telegram, r.rssi, r.heard, r.err = t, rssi, now, ""
	r.count++
	if err != nil {
		r.err = err.Error()
	}
	r.records = slices.Clone(r.records) // the one before may be on its way to the database
	for i, rec := range t.Records {
		same := func(o mbus.Record) bool { return o.Key == rec.Key }
		if slices.IndexFunc(t.Records, same) < i {
			continue // a tag reads the first with a header
		}
		at := slices.IndexFunc(r.records, same)
		if at < 0 {
			at = len(r.records)
			r.records = append(r.records, rec)
		}
		rec.Index = at
		r.records[at] = rec
	}
}

// admit gives a meter heard for the first time a place, nil when there is none
// for it: those with tags or a key always have one.
func (p *protocol) admit(id string, wanted bool) *meter {
	if _, hasKey := p.keys[id]; !wanted && !hasKey && len(p.meters) >= p.cfg.MaxMeters {
		if !p.full {
			log.Printf("%d meters heard (max_meters): the new ones without tags are not remembered", len(p.meters))
			p.full = true
		}
		return nil
	}
	m := &meter{}
	p.meters[id] = m
	return m
}

// save stores the rows that are due, without the radio waiting for the
// database.
func (p *protocol) save() {
	if p.r.DB == nil || !p.saving.TryLock() {
		return
	}
	now := time.Now()
	var due []row
	for id, m := range p.meters {
		r := &m.row
		if r.count > 0 && (now.Sub(r.saved) >= saveEvery || r.err != r.savedErr) {
			_, hasKey := p.keys[id]
			r.wanted = hasKey || len(p.points[id]) > 0
			due = append(due, *r)
			r.count, r.saved, r.savedErr = 0, now, r.err
		}
	}
	if len(due) == 0 {
		p.saving.Unlock()
		return
	}
	cfg := p.cfg
	bg.Go("wM-Bus catalog", func() {
		for i := range due {
			if err := p.store(&due[i], &cfg); err != nil {
				log.Printf("the meter %s was not stored: %v", due[i].telegram.Header.ID, err)
			}
		}
		p.saving.Unlock()
		p.mu.Lock()
		defer p.mu.Unlock()
		p.save() // those that were heard meanwhile
	})
}

func (p *protocol) store(r *row, cfg *wmbus.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	var records, rssi interface{}
	if len(r.records) > 0 {
		b, err := json.Marshal(r.records)
		if err != nil {
			return err
		}
		records = b
	}
	if r.rssi != 0 {
		rssi = r.rssi
	}
	h := &r.telegram.Header
	_, err := p.r.DB.ExecContext(ctx, `
		INSERT INTO wmbus_meters (gateway_id, meter_id, manufacturer, version, device_type, medium_name, mode, rssi_dbm,
			security, decrypted, error, records, telegrams, first_seen, last_seen)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10::text = '', NULLIF($10::text, ''), $11::jsonb, $12, $13::timestamptz, $13::timestamptz
		WHERE $14 OR EXISTS (SELECT 1 FROM wmbus_meters WHERE gateway_id = $1 AND meter_id = $2)
			OR (SELECT count(*) FROM wmbus_meters WHERE gateway_id = $1) < $15
		ON CONFLICT (gateway_id, meter_id) DO UPDATE SET manufacturer = EXCLUDED.manufacturer, version = EXCLUDED.version,
			device_type = EXCLUDED.device_type, medium_name = EXCLUDED.medium_name, mode = EXCLUDED.mode,
			rssi_dbm = COALESCE(EXCLUDED.rssi_dbm, wmbus_meters.rssi_dbm), security = EXCLUDED.security,
			decrypted = EXCLUDED.decrypted, error = EXCLUDED.error,
			records = COALESCE(EXCLUDED.records, wmbus_meters.records),
			telegrams = wmbus_meters.telegrams + EXCLUDED.telegrams, last_seen = EXCLUDED.last_seen`,
		p.r.GatewayID, h.ID, h.Manufacturer, int(h.Version), int(h.Medium), h.MediumName, cfg.Mode, rssi,
		r.telegram.Security, r.err, records, r.count, r.heard, r.wanted, cfg.MaxMeters)
	return err
}
