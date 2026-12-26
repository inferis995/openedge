package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/sunspec"
)

// The discovery of a SunSpec device: on request (sys/sunspec/discover/{gateway},
// {"base": 40000}, or {} to try 40000, 0 and 50000) the chain of its models is
// read and stored, registers and all, in sunspec_models. core-api decodes them
// (internal/sunspec) and makes the tags.

func sunspecTopic(gateway int) string { return fmt.Sprintf("sys/sunspec/discover/%d", gateway) }

func (p *protocol) onDiscover(_ string, payload []byte) {
	var req struct {
		Base *uint16 `json:"base"`
	}
	bases := sunspec.Bases
	if err := json.Unmarshal(payload, &req); err == nil && req.Base != nil {
		bases = []uint16{*req.Base}
	}
	bg.Go("sunspec discovery", func() { p.discover(bases) })
}

// discover reads the chain between one reading of the tags and the other, on
// the same connection.
func (p *protocol) discover(bases []uint16) {
	p.discovery("running", 0, "", nil)
	chain, base, err := p.walk(bases)
	if len(chain) == 0 {
		p.discovery("error", 0, fmt.Sprintf("no SunSpec device: %v", err), nil)
		return
	}
	if serr := p.saveChain(chain); serr != nil {
		p.discovery("error", 0, serr.Error(), &base)
		return
	}
	message := ""
	if err != nil {
		message = "chain cut short: " + err.Error()
	}
	p.discovery("done", len(chain), message, &base)
	s := sunspec.Summarize(chain)
	log.Printf("SunSpec: %s %s, models %v", s.Manufacturer, s.Model, s.Models)
}

func (p *protocol) walk(bases []uint16) (chain []sunspec.Found, base uint16, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := p.client.Load()
	if client == nil {
		return nil, 0, errors.New("the gateway is not configured")
	}
	read := func(at, n uint16) ([]uint16, error) { return client.ReadRegisters(ctx, int(at), int(n)) }
	for _, base = range bases {
		if chain, err = sunspec.WalkChain(read, base); len(chain) > 0 {
			break
		}
	}
	return chain, base, err
}

// saveTimeout is for what the discovery writes to the database.
const saveTimeout = 30 * time.Second

func (p *protocol) saveChain(chain []sunspec.Found) error {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	tx, err := p.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM sunspec_models WHERE gateway_id = $1`, p.r.GatewayID); err != nil {
		return err
	}
	for i := range chain {
		f := &chain[i]
		registers := make([]int64, len(f.Registers))
		for j, r := range f.Registers {
			registers[j] = int64(r)
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO sunspec_models (gateway_id, address, model_id, length, registers, read_at)
			VALUES ($1, $2, $3, $4, $5, now())`, p.r.GatewayID, f.Address, f.ID, f.Length, pq.Array(registers)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// discovery stores how the discovery is going.
func (p *protocol) discovery(status string, models int, message string, base *uint16) {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	var at interface{}
	if base != nil {
		at = int(*base)
	}
	if _, err := p.r.DB.ExecContext(ctx, `
		INSERT INTO sunspec_discovery (gateway_id, status, started_at, finished_at, models, error, base)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''), $5)
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE sunspec_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, models = EXCLUDED.models, error = EXCLUDED.error,
			base = COALESCE(EXCLUDED.base, sunspec_discovery.base)`,
		p.r.GatewayID, status, models, message, at); err != nil {
		log.Printf("SunSpec, the state of the discovery: %v", err)
	}
}
