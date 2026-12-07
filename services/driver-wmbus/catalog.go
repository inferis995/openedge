package main

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

// The catalog: every meter heard, in wmbus_meters, for the meters panel and
// the import. A meter is written when it is first heard or something about
// it changed (it now decrypts, or no longer does), else at most every
// writeEvery; telegrams heard meanwhile are counted. At most max_meters are
// kept: past them, a meter nobody imported or gave a key is not recorded.

const writeEvery = 30 * time.Second

type meterState struct {
	written   time.Time
	pending   *pendingWrite
	decrypted bool
	errText   string
	count     int64
}

type pendingWrite struct {
	tel  wmbus.Telegram
	rssi *int
	err  string
}

type catalog struct {
	d      *Driver
	mu     sync.Mutex
	meters map[string]*meterState
	known  int // meters in the table
	loaded bool
	full   bool
}

func newCatalog(d *Driver) *catalog {
	return &catalog{d: d, meters: map[string]*meterState{}}
}

func (c *catalog) load(ctx context.Context) {
	if c.loaded {
		return
	}
	c.loaded = true
	rows, err := c.d.database.QueryContext(ctx, `SELECT meter_id FROM wmbus_meters WHERE gateway_id = $1`, c.d.gatewayID)
	if err != nil {
		log.Printf("%s meters: %v", logPrefix, err)
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			c.meters[id] = &meterState{}
			c.known++
		}
	}
}

// seen records a telegram (decoded, or not: err says why).
func (c *catalog) seen(cfg *GatewayConfig, tel *wmbus.Telegram, rssi *int, decodeErr error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c.mu.Lock()
	c.load(ctx)
	st := c.meters[tel.ID]
	if st == nil {
		_, hasKey := cfg.Keys[tel.ID]
		c.d.configMu.RLock()
		_, hasTags := c.d.byMeter[tel.ID]
		c.d.configMu.RUnlock()
		if c.known >= cfg.WMBus.MaxMeters && !hasKey && !hasTags {
			if !c.full {
				log.Printf("%s %d meters recorded (max_meters): the others heard are not", logPrefix, c.known)
				c.full = true
			}
			c.mu.Unlock()
			return
		}
		st = &meterState{}
		c.meters[tel.ID] = st
		c.known++
	}
	st.count++
	errText := ""
	if decodeErr != nil {
		errText = decodeErr.Error()
	}
	decrypted := decodeErr == nil
	p := &pendingWrite{tel: *tel, rssi: rssi, err: errText}
	if st.written.IsZero() || decrypted != st.decrypted || errText != st.errText || time.Since(st.written) >= writeEvery {
		count := st.count
		st.count, st.pending = 0, nil
		st.written, st.decrypted, st.errText = time.Now(), decrypted, errText
		c.mu.Unlock()
		c.write(ctx, p, count)
		return
	}
	st.pending = p
	c.mu.Unlock()
}

// flush writes what is pending (every health tick).
func (c *catalog) flush() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type job struct {
		p     *pendingWrite
		count int64
	}
	var jobs []job
	c.mu.Lock()
	for _, st := range c.meters {
		if st.pending != nil && time.Since(st.written) >= writeEvery {
			jobs = append(jobs, job{st.pending, st.count})
			st.pending, st.count, st.written = nil, 0, time.Now()
		}
	}
	c.mu.Unlock()
	for _, j := range jobs {
		c.write(ctx, j.p, j.count)
	}
}

func (c *catalog) write(ctx context.Context, p *pendingWrite, count int64) {
	t := &p.tel
	var records []byte
	if t.Records != nil {
		records, _ = json.Marshal(t.Records)
	}
	cfg := c.d.cfg()
	mode := ""
	if cfg != nil {
		mode = cfg.WMBus.Mode
	}
	security := t.Security
	if t.ELLEncrypted && security == 0 {
		security = -1 // the extended link layer's AES-CTR
	}
	if _, err := c.d.database.ExecContext(ctx, `
		INSERT INTO wmbus_meters (gateway_id, meter_id, manufacturer, version, device_type, medium_name, mode, rssi_dbm,
			security, decrypted, error, records, telegrams, first_seen, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, ''), $12, $13, now(), now())
		ON CONFLICT (gateway_id, meter_id) DO UPDATE SET manufacturer = EXCLUDED.manufacturer, version = EXCLUDED.version,
			device_type = EXCLUDED.device_type, medium_name = EXCLUDED.medium_name, mode = EXCLUDED.mode,
			rssi_dbm = COALESCE(EXCLUDED.rssi_dbm, wmbus_meters.rssi_dbm), security = EXCLUDED.security,
			decrypted = EXCLUDED.decrypted, error = EXCLUDED.error,
			records = COALESCE(EXCLUDED.records, wmbus_meters.records),
			telegrams = wmbus_meters.telegrams + EXCLUDED.telegrams, last_seen = now()`,
		c.d.gatewayID, t.ID, t.Manufacturer, int(t.Version), int(t.DeviceType), t.MediumName, mode, p.rssi,
		security, p.err == "", p.err, nullJSON(records), count); err != nil {
		log.Printf("%s meter %s: %v", logPrefix, t.ID, err)
	}
}

func nullJSON(b []byte) interface{} {
	if len(b) == 0 {
		return nil
	}
	return b
}
