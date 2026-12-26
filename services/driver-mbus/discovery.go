package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
)

// The search for meters: on request (sys/mbus/discover/{gateway}) every primary
// address of a range is called, then every identification number, digit after
// digit. The meters found are stored in mbus_meters with their records, which
// core-api shows and makes tags of; mbus_discovery says how the search went.

func discoverTopic(gateway int) string { return fmt.Sprintf("sys/mbus/discover/%d", gateway) }

const (
	// A search by number, on a bus full of meters at 300 baud, is long.
	maxSearch   = 2 * time.Hour
	saveTimeout = 30 * time.Second
	// How often the catalog has the records of a meter that is read.
	saveEvery = time.Minute
)

type request struct {
	Mode string `json:"mode"` // primary, secondary or both
	Low  int    `json:"low"`
	High int    `json:"high"`
}

func (p *protocol) onDiscover(_ string, payload []byte) {
	req := request{High: mbus.MaxPrimary}
	if err := json.Unmarshal(payload, &req); err != nil {
		log.Printf("a request to search the bus that cannot be read: %v", err)
		return
	}
	bg.Go("M-Bus discovery", func() {
		p.scanning.Lock()
		defer p.scanning.Unlock()
		p.discover(req)
	})
}

// discover searches the bus while the tags are read: they take turns, meter by
// meter.
func (p *protocol) discover(req request) {
	p.discovery("running", 0, "")
	count, seen := 0, map[string]bool{}
	err := p.search(req, func(f mbus.Found) {
		if f.Telegram != nil {
			f.Secondary = f.Telegram.Header.ID
		}
		if f.Secondary == "" && f.Primary == 0 {
			return // the meters nobody gave an address to: the search by number tells them apart
		}
		if seen[f.Secondary] {
			return
		}
		seen[f.Secondary] = f.Secondary != ""
		count++
		if err := p.save(&f, true); err != nil {
			log.Printf("the meter %s was not stored: %v", f.Meter, err)
		}
	})
	switch {
	case err == nil:
		p.discovery("done", count, "")
	case errors.Is(err, context.Canceled):
		p.discovery("error", count, "the gateway was changed during the search: start it again")
	default:
		p.discovery("error", count, err.Error())
	}
}

func (p *protocol) search(req request, found func(mbus.Found)) error {
	client := p.client.Load()
	if client == nil {
		return errors.New("the gateway does not read a bus: it is off, simulated, or not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), maxSearch)
	defer cancel()
	if req.Mode != "secondary" {
		if err := client.ScanPrimary(ctx, req.Low, req.High, found); err != nil || req.Mode == "primary" {
			return err
		}
	}
	return client.ScanSecondary(ctx, found)
}

// discovery stores how the search is going.
func (p *protocol) discovery(status string, meters int, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if _, err := p.r.DB.ExecContext(ctx, `
		INSERT INTO mbus_discovery (gateway_id, status, started_at, finished_at, meters, error)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE mbus_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, meters = EXCLUDED.meters, error = EXCLUDED.error`,
		p.r.GatewayID, status, meters, message); err != nil {
		log.Printf("the state of the search for meters: %v", err)
	}
}

// interrupted closes a search that ended with the process that ran it, or that
// was asked for when none ran.
func (p *protocol) interrupted() {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if _, err := p.r.DB.ExecContext(ctx, `
		UPDATE mbus_discovery SET status = 'error', finished_at = now(), error = 'the driver was restarted: start the search again'
		WHERE gateway_id = $1 AND status IN ('requested', 'running')`, p.r.GatewayID); err != nil {
		log.Printf("the state of the search for meters: %v", err)
	}
}

// note has the catalog follow a meter that is read: its records once a
// minute, and at once when it stops or starts answering. The bus does not wait
// for the database.
func (p *protocol) note(m *meter) {
	if p.r.DB == nil || (time.Since(m.saved) < saveEvery && m.savedErr == (m.err != nil)) || !p.saving.TryLock() {
		return
	}
	m.saved, m.savedErr = time.Now(), m.err != nil
	f := mbus.Found{Meter: m.Meter, Err: m.err}
	if m.err == nil {
		f.Telegram, f.Secondary = m.telegram, m.telegram.Header.ID
	}
	bg.Go("M-Bus catalog", func() {
		defer p.saving.Unlock()
		if err := p.save(&f, false); err != nil {
			log.Printf("the meter %s was not stored: %v", f.Meter, err)
		}
	})
}

// save stores what a meter said, or that it did not: then its last records
// stay, with their time. One that never spoke is stored only if a search found
// it.
func (p *protocol) save(f *mbus.Found, found bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	address, message := f.String(), ""
	var primary, records interface{}
	if f.Primary > 0 {
		primary, address = f.Primary, mbus.Meter{Primary: f.Primary}.String()
	}
	if f.Err != nil {
		message = f.Err.Error()
	}
	t := f.Telegram
	if t == nil {
		_, err := p.r.DB.ExecContext(ctx, `
			INSERT INTO mbus_meters (gateway_id, address, primary_address, secondary, error)
			SELECT $1, $2, $3, $4, $5 WHERE $6 OR EXISTS (SELECT 1 FROM mbus_meters WHERE gateway_id = $1 AND address = $2)
			ON CONFLICT (gateway_id, address) DO UPDATE SET error = EXCLUDED.error`,
			p.r.GatewayID, address, primary, f.Secondary, message, found)
		return err
	}
	if t.Rest != nil {
		message = "only a part of the answer arrived: " + t.Rest.Error()
	}
	records, err := json.Marshal(t.Records)
	if err != nil {
		return err
	}
	h := &t.Header
	_, err = p.r.DB.ExecContext(ctx, `
		INSERT INTO mbus_meters (gateway_id, address, primary_address, secondary, manufacturer, version, medium,
			medium_name, records, read_at, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now(), NULLIF($10, ''))
		ON CONFLICT (gateway_id, address) DO UPDATE SET primary_address = COALESCE(EXCLUDED.primary_address, mbus_meters.primary_address),
			secondary = EXCLUDED.secondary, manufacturer = EXCLUDED.manufacturer, version = EXCLUDED.version,
			medium = EXCLUDED.medium, medium_name = EXCLUDED.medium_name, records = EXCLUDED.records,
			read_at = now(), error = EXCLUDED.error`,
		p.r.GatewayID, address, primary, h.ID, h.Manufacturer, int(h.Version), int(h.Medium), h.MediumName, records, message)
	return err
}
