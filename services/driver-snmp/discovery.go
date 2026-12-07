package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// Discovery: on request (sys/snmp/discover/{gateway}) the driver walks the
// agent's subtrees, the presets' (system, interfaces, ups, entity_sensor)
// and any OIDs given, and records what it found in snmp_objects with the
// value at the time; core-api names them and offers them for import.
// snmp_discovery says how the walk went and who the agent is.
//
//	{"presets": ["system", "ups"], "roots": ["1.3.6.1.4.1.318.1.1.1"]}

// maxObjects stops a walk of a large agent (a core switch's tables).
const maxObjects = 5000

type discoverRequest struct {
	Presets []string `json:"presets"`
	Roots   []string `json:"roots"`
}

func (d *Driver) handleDiscover(_ string, payload []byte) {
	var req discoverRequest
	_ = json.Unmarshal(payload, &req)
	select {
	case d.discoverCh <- req:
	default:
		log.Printf("%s a walk is already queued", logPrefix)
	}
}

type walkRoot struct{ oid, preset string }

// walkRoots are the subtrees a request asks for: its presets' (all four
// when it names neither presets nor OIDs) and its OIDs.
func walkRoots(req *discoverRequest) []walkRoot {
	presets := req.Presets
	if len(presets) == 0 && len(req.Roots) == 0 {
		presets = []string{"system", "interfaces", "ups", "entity_sensor"}
	}
	var roots []walkRoot
	for _, k := range presets {
		if p, ok := snmp.PresetByKey(k); ok {
			for _, r := range p.Roots {
				roots = append(roots, walkRoot{r, p.Key})
			}
		}
	}
	for _, r := range req.Roots {
		if oid, err := snmp.NormalizeOID(r); err == nil {
			roots = append(roots, walkRoot{oid, "custom"})
		}
	}
	return roots
}

// agentIdentity picks sysDescr, sysName and sysObjectID out of a walk.
func agentIdentity(found []walked) map[string]string {
	sys := map[string]string{}
	for _, w := range found {
		switch w.oid {
		case ".1.3.6.1.2.1.1.1.0":
			sys["sys_descr"] = w.value
		case ".1.3.6.1.2.1.1.5.0":
			sys["sys_name"] = w.value
		case ".1.3.6.1.2.1.1.2.0":
			sys["sys_object_id"] = w.value
		}
	}
	return sys
}

type walked struct {
	oid, preset, typ, value string
}

func (d *Driver) discover(req discoverRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	d.setDiscovery(ctx, "running", 0, "", nil)
	roots := walkRoots(&req)
	var found []walked
	var firstErr error
	full := false
	d.agentMu.Lock()
	c := d.client
	for _, r := range roots {
		if c == nil || full {
			break
		}
		err := c.Walk(ctx, r.oid, func(p gosnmp.SnmpPDU) error {
			if len(found) >= maxObjects {
				full = true
				return fmt.Errorf("stopped at %d objects", maxObjects)
			}
			found = append(found, walked{oid: p.Name, preset: r.preset, typ: snmp.TypeName(p.Type), value: snmp.Text(p)})
			return nil
		})
		if err != nil && !full {
			log.Printf("%s walk %s: %v", logPrefix, r.oid, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("walk %s: %w", strings.TrimPrefix(r.oid, "."), err)
			}
			c.Reset()
		}
	}
	d.agentMu.Unlock()
	d.saveObjects(ctx, found)
	sys := agentIdentity(found)
	status, msg := "done", ""
	switch {
	case firstErr != nil && len(found) == 0:
		status, msg = "error", firstErr.Error()
	case firstErr != nil:
		msg = firstErr.Error()
	case full:
		msg = fmt.Sprintf("stopped at %d objects: walk fewer subtrees", maxObjects)
	}
	d.setDiscovery(ctx, status, len(found), msg, sys)
	log.Printf("%s walk %s: %d objects", logPrefix, status, len(found))
}

func (d *Driver) setDiscovery(ctx context.Context, status string, objects int, errMsg string, sys map[string]string) {
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO snmp_discovery (gateway_id, status, started_at, finished_at, objects, error, sys_descr, sys_name, sys_object_id)
		VALUES ($1, $2, now(), CASE WHEN $2 IN ('done','error') THEN now() END, $3, NULLIF($4, ''), $5, $6, $7)
		ON CONFLICT (gateway_id) DO UPDATE SET status = EXCLUDED.status,
			started_at = CASE WHEN EXCLUDED.status = 'running' THEN now() ELSE snmp_discovery.started_at END,
			finished_at = EXCLUDED.finished_at, objects = EXCLUDED.objects, error = EXCLUDED.error,
			sys_descr = COALESCE(NULLIF(EXCLUDED.sys_descr, ''), snmp_discovery.sys_descr),
			sys_name = COALESCE(NULLIF(EXCLUDED.sys_name, ''), snmp_discovery.sys_name),
			sys_object_id = COALESCE(NULLIF(EXCLUDED.sys_object_id, ''), snmp_discovery.sys_object_id)`,
		d.gatewayID, status, objects, errMsg, sys["sys_descr"], sys["sys_name"], sys["sys_object_id"]); err != nil {
		log.Printf("%s discovery status: %v", logPrefix, err)
	}
}

// saveObjects replaces the catalog of the subtrees walked with what was
// found.
func (d *Driver) saveObjects(ctx context.Context, found []walked) {
	tx, err := d.database.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("%s objects: %v", logPrefix, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	presets := map[string]bool{}
	for _, w := range found {
		presets[w.preset] = true
	}
	for p := range presets {
		if _, err := tx.ExecContext(ctx, `DELETE FROM snmp_objects WHERE gateway_id = $1 AND preset = $2`, d.gatewayID, p); err != nil {
			log.Printf("%s objects: %v", logPrefix, err)
			return
		}
	}
	for _, w := range found {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO snmp_objects (gateway_id, oid, preset, type, value, walked_at)
			VALUES ($1, $2, $3, $4, $5, now())
			ON CONFLICT (gateway_id, oid) DO UPDATE SET preset = EXCLUDED.preset, type = EXCLUDED.type,
				value = EXCLUDED.value, walked_at = now()`,
			d.gatewayID, strings.TrimPrefix(w.oid, "."), w.preset, w.typ, truncate(w.value, 500)); err != nil {
			log.Printf("%s objects: %v", logPrefix, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("%s objects: %v", logPrefix, err)
	}
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
