package nis2

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/otids"
)

// IDSIncidentOpener is the incident module's side of the passive IDS's hook
// (docs/modules/OT_IDS.md, otids.SetIncidentOpener): a detection opens an incident
// of source ot_finding, with the detection's OT assets as the affected
// assets, the source address as an indicator, the detection and its alarm
// in the source reference. An organization without nis2_incidents answers
// otids.ErrNoIncidents.
func IDSIncidentOpener(db *sql.DB) otids.IncidentOpener {
	return func(ctx context.Context, org int, d *otids.Detection) (int64, error) {
		if !modules.Enabled(ctx, db, org, modules.NIS2Incidents) {
			return 0, otids.ErrNoIncidents
		}
		return (&Store{DB: db}).CreateFromDetection(ctx, org, d)
	}
}

// severityOfDetection maps the IDS's severities to the incident's.
func severityOfDetection(s string) string {
	switch s {
	case "critical":
		return "critical"
	case "high":
		return "high"
	case "warning":
		return "medium"
	}
	return "low"
}

// CreateFromDetection opens the incident of an IDS detection.
func (s *Store) CreateFromDetection(ctx context.Context, org int, d *otids.Detection) (int64, error) {
	a := &Actor{Username: "ot-ids", Name: "IDS OT", Member: true, Manager: true}
	title := d.Title
	if len(title) > 200 {
		title = title[:197] + "…"
	}
	desc := fmt.Sprintf("Rilevamento IDS #%d (%s, gravità %s) del sensore %s: %s.\nPrima osservazione %s, ultima %s, %d volte.",
		d.ID, d.Kind, d.Severity, d.SensorName, d.Title, d.FirstSeen.Format(time.RFC3339), d.LastSeen.Format(time.RFC3339), d.Occurrences)
	sev := severityOfDetection(d.Severity)
	src := "ot_finding"
	now := s.now()
	detected := d.LastSeen
	if detected.IsZero() || detected.After(now) {
		detected = now
	}
	occurred := d.FirstSeen
	if occurred.IsZero() || occurred.After(detected) {
		occurred = detected
	}
	ref := map[string]interface{}{"detection_id": d.ID, "kind": d.Kind, "sensor_id": d.SensorID}
	if d.AlarmEventID != nil {
		ref["alarm_event_id"] = *d.AlarmEventID
	}
	var assets []Asset
	for _, x := range []struct {
		id         *int64
		name, ip   string
		role, zone string
	}{{d.SrcAssetID, d.SrcAssetName, d.SrcIP, "sorgente", d.SrcZoneName}, {d.DstAssetID, d.DstAssetName, d.DstIP, "destinazione", d.DstZoneName}} {
		if x.id == nil {
			continue
		}
		label := strings.TrimSpace(x.name)
		if label == "" {
			label = x.ip
		}
		note := x.role
		if x.zone != "" {
			note += ", zona " + x.zone
		}
		assets = append(assets, Asset{Kind: "asset", Label: label, AssetID: x.id, Note: note})
	}
	in := &Input{Title: &title, Description: &desc, Severity: &sev, Source: &src, SourceRef: &ref, DetectedAt: &detected, OccurredAt: &occurred}
	if len(assets) > 0 {
		in.Assets = &assets
	}
	if d.SrcIP != "" && !otids.Plant(d.SrcIP) {
		iocs := []IOC{{Type: "ip", Value: d.SrcIP, Note: "sorgente del rilevamento IDS"}}
		in.IOCs = &iocs
	}
	x, err := s.Create(ctx, org, in, a)
	if err != nil {
		return 0, err
	}
	return x.ID, nil
}
