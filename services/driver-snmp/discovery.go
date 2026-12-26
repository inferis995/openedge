package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// The walk of the agent: on request (sys/snmp/discover/{gateway}) what is under
// the presets and the OIDs asked for goes to snmp_objects, from where core-api
// makes the tags of the gateway, and how it went to snmp_discovery.

const (
	walkLimit = 10 * time.Minute
	saveLimit = 30 * time.Second
	// maxObjects stops the walk of a large agent: the tables of a core switch.
	maxObjects = 5000
	maxText    = 500
)

func discoverTopic(gateway int) string { return fmt.Sprintf("sys/snmp/discover/%d", gateway) }

type walkRequest struct {
	Presets []string `json:"presets"`
	Roots   []string `json:"roots"`
}

func (p *protocol) onDiscover(_ string, payload []byte) {
	var req walkRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		log.Printf("a request to walk the agent that is not one: %v", err)
		return
	}
	if !p.walking.CompareAndSwap(false, true) {
		return // the one that runs answers for this too
	}
	bg.Go("walking the agent", func() {
		defer p.walking.Store(false)
		p.discover(&req)
	})
}

type object struct{ oid, preset, kind, value string }

// roots are the subtrees of a request, by OID, each with its preset: all the
// presets when it names nothing.
func (r *walkRequest) roots() (oids []string, preset map[string]string) {
	preset = map[string]string{}
	add := func(oid, name string) {
		if _, ok := preset[oid]; !ok {
			oids, preset[oid] = append(oids, oid), name
		}
	}
	for _, known := range snmp.Presets {
		for _, name := range r.Presets {
			if name == known.Key {
				for _, oid := range known.Roots {
					add(oid, known.Key)
				}
			}
		}
		if len(r.Presets) == 0 && len(r.Roots) == 0 {
			for _, oid := range known.Roots {
				add(oid, known.Key)
			}
		}
	}
	for _, s := range r.Roots {
		if oid, err := snmp.NormalizeOID(s); err == nil {
			add(oid, "custom")
		}
	}
	return oids, preset
}

var errFull = fmt.Errorf("stopped at %d objects: ask for less of the agent", maxObjects)

// discover walks on a socket of its own, and the readings go on.
func (p *protocol) discover(req *walkRequest) {
	p.saveState("running", 0, "", nil)
	cfg := p.cfg.Load()
	if cfg == nil {
		p.saveState("error", 0, "the gateway is switched off or not configured", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), walkLimit)
	defer cancel()
	c := snmp.NewClient(cfg)
	defer c.Close()
	var found []object
	var failed error
	oids, preset := req.roots()
	var walked []string
	for _, root := range oids {
		before := len(found)
		err := c.Walk(ctx, root, func(v gosnmp.SnmpPDU) error {
			if len(found) == maxObjects {
				return errFull
			}
			text := []rune(snmp.Text(&v))
			found = append(found, object{v.Name[1:], preset[root], snmp.TypeName(v.Type), string(text[:min(len(text), maxText)])})
			return nil
		})
		if err != nil {
			failed = cmp.Or(failed, fmt.Errorf("%s: %w", root[1:], err))
		}
		if err == nil || len(found) > before { // else what an earlier walk found is the best there is
			walked = append(walked, root)
		}
		if errors.Is(err, errFull) || ctx.Err() != nil {
			break
		}
	}
	message := ""
	if failed != nil {
		message = failed.Error()
	}
	if len(walked) == 0 {
		p.saveState("error", 0, message, nil)
		return
	}
	if err := p.saveObjects(walked, found); err != nil {
		p.saveState("error", 0, err.Error(), nil)
		return
	}
	p.saveState("done", len(found), message, found)
	log.Printf("walk: %d objects", len(found))
}

// saveObjects replaces what there was under the subtrees walked.
func (p *protocol) saveObjects(roots []string, found []object) error {
	ctx, cancel := context.WithTimeout(context.Background(), saveLimit)
	defer cancel()
	tx, err := p.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, root := range roots {
		if _, err := tx.ExecContext(ctx, `DELETE FROM snmp_objects WHERE gateway_id = $1 AND (oid = $2 OR oid LIKE $2 || '.%')`,
			p.r.GatewayID, root[1:]); err != nil {
			return err
		}
	}
	for _, o := range found {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO snmp_objects (gateway_id, oid, preset, type, value, walked_at) VALUES ($1, $2, $3, $4, $5, now())
			ON CONFLICT (gateway_id, oid) DO NOTHING`, p.r.GatewayID, o.oid, o.preset, o.kind, o.value); err != nil {
			return fmt.Errorf("object %s: %w", o.oid, err)
		}
	}
	return tx.Commit()
}

// saveState stores how the walk is going, and who the agent said it is.
func (p *protocol) saveState(status string, objects int, message string, found []object) {
	var descr, name, id string
	for _, o := range found {
		switch o.oid {
		case identity["sysDescr"]:
			descr = o.value
		case identity["sysName"]:
			name = o.value
		case identity["sysObjectID"]:
			id = o.value
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveLimit)
	defer cancel()
	if _, err := p.r.DB.ExecContext(ctx, `
		INSERT INTO snmp_discovery (gateway_id, status, started_at, finished_at, objects, error, sys_descr, sys_name, sys_object_id)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE snmp_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, objects = EXCLUDED.objects, error = EXCLUDED.error,
			sys_descr = COALESCE(EXCLUDED.sys_descr, snmp_discovery.sys_descr),
			sys_name = COALESCE(EXCLUDED.sys_name, snmp_discovery.sys_name),
			sys_object_id = COALESCE(EXCLUDED.sys_object_id, snmp_discovery.sys_object_id)`,
		p.r.GatewayID, status, objects, message, descr, name, id); err != nil {
		log.Printf("the state of the walk: %v", err)
	}
}
