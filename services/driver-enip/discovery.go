package main

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/enip"
)

// Discovery: on request (sys/enip/discover/{gateway}) the driver reads the
// device's identity and, from a Logix controller, its tag list (controller
// and program scope, with the members of its structures) into enip_tags,
// where core-api offers them for import. A device that is not a Logix has
// no tag list: its identity is still recorded, and its data is read by
// attribute.

type discoverRequest struct{}

func (d *Driver) handleDiscover(_ string, _ []byte) {
	select {
	case d.discoverCh <- discoverRequest{}:
	default:
		log.Printf("%s an upload is already queued", logPrefix)
	}
}

func (d *Driver) discover(discoverRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	d.setDiscovery(ctx, "running", 0, "", nil)
	d.plcMu.Lock()
	id, idErr := d.client.ReadIdentity(ctx)
	var tags []enip.TagInfo
	var err error
	if idErr == nil {
		tags, err = d.client.ListTags(ctx)
	} else {
		err = idErr
	}
	if err != nil {
		d.client.Close()
	}
	d.plcMu.Unlock()
	if idErr == nil {
		d.saveTags(ctx, tags)
	}
	status, msg := "done", ""
	switch {
	case idErr != nil:
		status, msg = "error", idErr.Error()
	case err != nil:
		// A device with no Symbol object: not a Logix. Its identity is
		// enough to read it by attribute.
		msg = "no tag list (not a Logix controller?): " + err.Error()
	}
	d.setDiscovery(ctx, status, len(tags), msg, &id)
	log.Printf("%s upload %s: %s, %d tags", logPrefix, status, id.ProductName, len(tags))
}

func (d *Driver) setDiscovery(ctx context.Context, status string, tags int, errMsg string, id *enip.Identity) {
	var product, vendor, revision, serial string
	if id != nil {
		product, revision, serial = id.ProductName, id.Revision, id.Serial
		vendor = id.VendorName
		if vendor == "" && id.Vendor != 0 {
			vendor = "vendor " + strconv.Itoa(int(id.Vendor))
		}
	}
	if _, err := d.database.ExecContext(ctx, `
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
		d.gatewayID, status, tags, errMsg, product, vendor, revision, serial); err != nil {
		log.Printf("%s discovery status: %v", logPrefix, err)
	}
}

// saveTags replaces the uploaded list.
func (d *Driver) saveTags(ctx context.Context, tags []enip.TagInfo) {
	tx, err := d.database.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("%s tags: %v", logPrefix, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM enip_tags WHERE gateway_id = $1`, d.gatewayID); err != nil {
		log.Printf("%s tags: %v", logPrefix, err)
		return
	}
	for i := range tags {
		t := &tags[i]
		var members []byte
		if len(t.Members) > 0 {
			members, _ = json.Marshal(t.Members)
		}
		dims := make([]int64, len(t.Dims))
		for j, v := range t.Dims {
			dims[j] = int64(v)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO enip_tags (gateway_id, name, program, type, type_code, dims, members, uploaded_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now())
			ON CONFLICT (gateway_id, name) DO NOTHING`,
			d.gatewayID, t.Name, t.Program, t.Type, int(t.Code), pq.Array(dims), members); err != nil {
			log.Printf("%s tag %s: %v", logPrefix, t.Name, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("%s tags: %v", logPrefix, err)
	}
}
