package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/modbus"
	"github.com/ralph/industrial-edge-middleware/internal/sunspec"
)

// SunSpec discovery: on request (sys/sunspec/discover/{gateway}, {"base":
// 40000} or {} to try 40000, 0 and 50000) the driver walks the device's
// SunSpec model chain and stores each model's registers in sunspec_models;
// core-api decodes them (internal/sunspec) and imports tags from them.

func sunspecTopic(gatewayID int) string { return fmt.Sprintf("sys/sunspec/discover/%d", gatewayID) }

func (d *Driver) handleSunSpecDiscover(_ string, payload []byte) {
	var req struct {
		Base *int `json:"base"`
	}
	_ = json.Unmarshal(payload, &req)
	go d.sunspecDiscover(req.Base)
}

func (d *Driver) sunspecDiscover(base *int) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	d.setSunSpecStatus(ctx, "running", 0, "", nil)
	client := d.getModbusClient()
	if client == nil || !client.IsConnected() {
		d.configMu.RLock()
		cfg := d.config
		d.configMu.RUnlock()
		if cfg == nil {
			d.setSunSpecStatus(ctx, "error", 0, "the driver has no configuration", nil)
			return
		}
		c, err := modbus.NewClientFromConfig(cfg.Gateway.ConnectionConfig)
		if err == nil {
			err = c.ConnectWithRetry(2, time.Second)
		}
		if err != nil {
			d.setSunSpecStatus(ctx, "error", 0, err.Error(), nil)
			return
		}
		defer func() { _ = c.Disconnect() }()
		client = c
	}
	read := func(addr, n uint16) ([]uint16, error) {
		b, err := client.ReadHoldingRegisters(addr, n)
		if err != nil {
			return nil, err
		}
		out := make([]uint16, len(b)/2)
		for i := range out {
			out[i] = binary.BigEndian.Uint16(b[2*i:])
		}
		return out, nil
	}
	bases := sunspec.Bases
	if base != nil && *base >= 0 && *base <= 65535 {
		bases = []uint16{uint16(*base)}
	}
	var chain []sunspec.Found
	var used *int
	var lastErr error
	for _, b := range bases {
		c, err := sunspec.WalkChain(read, b)
		if len(c) > 0 {
			chain, lastErr = c, err
			v := int(b)
			used = &v
			break
		}
		lastErr = err
	}
	if len(chain) == 0 {
		d.setSunSpecStatus(ctx, "error", 0, fmt.Sprintf("no SunSpec device: %v", lastErr), nil)
		return
	}
	if err := d.saveSunSpec(ctx, chain); err != nil {
		d.setSunSpecStatus(ctx, "error", 0, err.Error(), used)
		return
	}
	msg := ""
	if lastErr != nil {
		msg = "chain cut short: " + lastErr.Error()
	}
	d.setSunSpecStatus(ctx, "done", len(chain), msg, used)
	s := sunspec.Summarize(chain)
	log.Printf("[DRIVER] SunSpec: %s %s, models %v", s.Manufacturer, s.Model, s.Models)
}

func (d *Driver) saveSunSpec(ctx context.Context, chain []sunspec.Found) error {
	tx, err := d.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM sunspec_models WHERE gateway_id = $1`, d.gatewayID); err != nil {
		return err
	}
	for i := range chain {
		regs := make([]int64, len(chain[i].Registers))
		for j, r := range chain[i].Registers {
			regs[j] = int64(r)
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO sunspec_models (gateway_id, address, model_id, length, registers, read_at)
			VALUES ($1, $2, $3, $4, $5, now())`, d.gatewayID, chain[i].Address, chain[i].ID, chain[i].Length,
			pq.Array(regs)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *Driver) setSunSpecStatus(ctx context.Context, status string, models int, errMsg string, base *int) {
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO sunspec_discovery (gateway_id, status, started_at, finished_at, models, error, base)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''), $5)
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE sunspec_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, models = EXCLUDED.models, error = EXCLUDED.error,
			base = COALESCE(EXCLUDED.base, sunspec_discovery.base)`,
		d.gatewayID, status, models, errMsg, base); err != nil {
		log.Printf("[DRIVER] SunSpec status: %v", err)
	}
}
