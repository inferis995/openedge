package main

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mbus"
)

// Discovery: on request (sys/mbus/discover/{gateway}), the driver asks the
// bus for its meters: every primary address in a range, and/or the
// secondary address search. Each meter found, with its records as it
// answered, goes into mbus_meters, where core-api shows them for import;
// mbus_discovery says how the scan went.
//
//	{"mode": "both", "low": 0, "high": 250}

type discoverRequest struct {
	Mode string `json:"mode"` // primary, secondary or both (default)
	Low  *int   `json:"low"`
	High *int   `json:"high"`
}

func (d *Driver) handleDiscover(_ string, payload []byte) {
	var req discoverRequest
	_ = json.Unmarshal(payload, &req)
	select {
	case d.discoverCh <- req:
	default:
		log.Printf("%s a scan is already queued", logPrefix)
	}
}

func (d *Driver) discover(req discoverRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	d.setDiscovery(ctx, "running", 0, "")
	low, high := 0, mbus.MaxPrimary
	if req.Low != nil {
		low = *req.Low
	}
	if req.High != nil {
		high = *req.High
	}
	count := 0
	seen := map[string]bool{}
	found := func(f mbus.Found) {
		if f.Secondary != "" && seen[f.Secondary] {
			return
		}
		seen[f.Secondary] = true
		count++
		key := f.Secondary
		if f.Primary > 0 && f.Primary < mbus.MaxPrimary {
			key = strconv.Itoa(f.Primary) // its own primary address: the shorter code
		}
		var ferr error
		if f.Err != "" {
			ferr = errText(f.Err)
		}
		d.saveMeter(ctx, key, f.Primary, f.Telegram, ferr)
		log.Printf("%s found meter %s (primary %d)", logPrefix, f.Secondary, f.Primary)
	}
	d.busMu.Lock()
	c := d.client
	var err error
	if c != nil && req.Mode != "secondary" {
		err = c.ScanPrimary(ctx, low, high, found)
	}
	if c != nil && err == nil && req.Mode != "primary" {
		err = c.ScanSecondary(ctx, found)
	}
	d.busMu.Unlock()
	status, msg := "done", ""
	if err != nil {
		status, msg = "error", err.Error()
	}
	d.setDiscovery(ctx, status, count, msg)
	log.Printf("%s scan %s: %d meters", logPrefix, status, count)
}

type errText string

func (e errText) Error() string { return string(e) }

func (d *Driver) setDiscovery(ctx context.Context, status string, meters int, errMsg string) {
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO mbus_discovery (gateway_id, status, started_at, finished_at, meters, error)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE mbus_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, meters = EXCLUDED.meters, error = EXCLUDED.error`,
		d.gatewayID, status, meters, errMsg); err != nil {
		log.Printf("%s discovery status: %v", logPrefix, err)
	}
}

// saveMeter records a meter and its last answer (or why it gave none).
func (d *Driver) saveMeter(ctx context.Context, address string, primary int, t *mbus.Telegram, readErr error) {
	errMsg := ""
	if readErr != nil {
		errMsg = readErr.Error()
	}
	if t == nil {
		if _, err := d.database.ExecContext(ctx, `
			UPDATE mbus_meters SET error = $3, read_at = now() WHERE gateway_id = $1 AND address = $2`,
			d.gatewayID, address, errMsg); err != nil {
			log.Printf("%s meter %s: %v", logPrefix, address, err)
		}
		return
	}
	records, _ := json.Marshal(t.Records)
	var prim interface{}
	if primary >= 0 {
		prim = primary
	}
	h := t.Header
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO mbus_meters (gateway_id, address, primary_address, secondary, manufacturer, version, medium,
			medium_name, records, read_at, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now(), NULLIF($10, ''))
		ON CONFLICT (gateway_id, address) DO UPDATE SET primary_address = COALESCE(EXCLUDED.primary_address, mbus_meters.primary_address),
			secondary = EXCLUDED.secondary, manufacturer = EXCLUDED.manufacturer, version = EXCLUDED.version,
			medium = EXCLUDED.medium, medium_name = EXCLUDED.medium_name, records = EXCLUDED.records,
			read_at = now(), error = EXCLUDED.error`,
		d.gatewayID, address, prim, h.ID, h.Manufacturer, int(h.Version), int(h.Medium), h.MediumName, records, errMsg); err != nil {
		log.Printf("%s meter %s: %v", logPrefix, address, err)
	}
}
