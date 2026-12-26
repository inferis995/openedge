package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/enip"
)

// The upload of the controller's tag list: on request
// (sys/enip/discover/{gateway}) what the device is goes to enip_discovery and
// its tags, with the members of their structures, to enip_tags, from where
// core-api makes the tags of the gateway.

const (
	uploadLimit = 5 * time.Minute
	saveTimeout = 30 * time.Second
)

func discoverTopic(gateway int) string { return fmt.Sprintf("sys/enip/discover/%d", gateway) }

func (p *protocol) onDiscover(string, []byte) {
	if !p.uploading.CompareAndSwap(false, true) {
		return // the one that runs answers for this too
	}
	bg.Go("tag list upload", func() {
		defer p.uploading.Store(false)
		p.discover()
	})
}

// discover reads the list on a connection of its own, and the readings go on: a
// large program takes minutes.
func (p *protocol) discover() {
	p.saveState("running", 0, "", &enip.Identity{})
	cfg := p.cfg.Load()
	if cfg == nil {
		p.saveState("error", 0, "the gateway is switched off or not configured", &enip.Identity{})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), uploadLimit)
	defer cancel()
	c := enip.NewClient(cfg)
	defer c.Close()
	id, err := c.ReadIdentity(ctx)
	var tags []enip.TagInfo
	if !enip.Lost(err) {
		tags, err = c.ListTags(ctx)
	}
	message := ""
	if err != nil && !enip.Lost(err) {
		// Not a Logix: what the device is says enough to read it by attribute.
		message, err = "the device has no list of tags: "+err.Error(), nil
	}
	if err == nil {
		err = p.saveTags(tags)
	}
	if err != nil {
		p.saveState("error", 0, err.Error(), &id)
		return
	}
	p.saveState("done", len(tags), message, &id)
	log.Printf("upload: %s, %d tags", id.ProductName, len(tags))
}

// saveTags replaces the uploaded list.
func (p *protocol) saveTags(tags []enip.TagInfo) error {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	tx, err := p.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM enip_tags WHERE gateway_id = $1`, p.r.GatewayID); err != nil {
		return err
	}
	for i := range tags {
		t := &tags[i]
		var members []byte
		if len(t.Members) > 0 {
			if members, err = json.Marshal(t.Members); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO enip_tags (gateway_id, name, program, type, type_code, dims, members, uploaded_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now())
			ON CONFLICT (gateway_id, name) DO NOTHING`,
			p.r.GatewayID, t.Name, t.Program, t.Type, int(t.Code), pq.Array(t.Dims), members); err != nil {
			return fmt.Errorf("tag %s: %w", t.Name, err)
		}
	}
	return tx.Commit()
}

// saveState stores how the upload is going, and what the device is.
func (p *protocol) saveState(status string, tags int, message string, id *enip.Identity) {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if _, err := p.r.DB.ExecContext(ctx, `
		INSERT INTO enip_discovery (gateway_id, status, started_at, finished_at, tags, error, product_name, vendor, revision, serial)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''),
			NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''), NULLIF($8, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE enip_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, tags = EXCLUDED.tags, error = EXCLUDED.error,
			product_name = COALESCE(EXCLUDED.product_name, enip_discovery.product_name),
			vendor = COALESCE(EXCLUDED.vendor, enip_discovery.vendor),
			revision = COALESCE(EXCLUDED.revision, enip_discovery.revision),
			serial = COALESCE(EXCLUDED.serial, enip_discovery.serial)`,
		p.r.GatewayID, status, tags, message, id.ProductName, id.VendorName, id.Revision, id.Serial); err != nil {
		log.Printf("the state of the upload: %v", err)
	}
}
