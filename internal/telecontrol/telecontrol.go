// Package telecontrol is what the telecontrol drivers (driver-iec104,
// driver-dnp3) and core-api share: the state of a gateway's link to its
// remote station (connected, which address, last frame, last event and its
// source time, the store-and-forward backlog) and the points the station
// reported (for import), both kept in the database by the driver.
package telecontrol

import (
	"context"
	"database/sql"
	"time"
)

// Link is a gateway's link to its station, as the driver last wrote it.
type Link struct {
	GatewayID  int        `json:"gateway_id"`
	Protocol   string     `json:"protocol"`
	Connected  bool       `json:"connected"`
	Address    string     `json:"address"`
	LastRx     *time.Time `json:"last_rx"`
	LastEvent  *time.Time `json:"last_event_at"`
	LastSource *time.Time `json:"last_source_time"`
	// LagMs is the arrival time minus the source time of the last event
	// that carried one.
	LagMs       *int64     `json:"lag_ms"`
	Events      int64      `json:"events"`
	SpoolBytes  int64      `json:"spool_bytes"`
	Info        string     `json:"info"`
	Discovery   string     `json:"discovery_status"`
	DiscoveryAt *time.Time `json:"discovery_at"`
	DiscoveryEr string     `json:"discovery_error,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Point is a point the station reported.
type Point struct {
	Address    string     `json:"address"` // the tag code without type: "1/1001", "30/5"
	Kind       string     `json:"kind"`    // sp, dp, me_nc… / bi, ai, counter…
	TypeName   string     `json:"type"`    // M_SP_TB_1, g32v7…
	DataType   string     `json:"data_type"`
	Value      float64    `json:"value"`
	Quality    int        `json:"quality"`
	Flags      string     `json:"flags"`
	Cause      string     `json:"cause"`
	SourceTime *time.Time `json:"source_time"`
	SeenAt     time.Time  `json:"seen_at"`
	Imported   bool       `json:"imported"`
}

func nullTime(t *time.Time) interface{} {
	if t == nil || t.IsZero() {
		return nil
	}
	return *t
}

// SaveLink writes the link's state (not the discovery's).
func SaveLink(ctx context.Context, db *sql.DB, l *Link) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO telecontrol_links (gateway_id, protocol, connected, address, last_rx, last_event_at,
			last_source_time, lag_ms, events, spool_bytes, info, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
		ON CONFLICT (gateway_id) DO UPDATE SET protocol = EXCLUDED.protocol, connected = EXCLUDED.connected,
			address = EXCLUDED.address, last_rx = COALESCE(EXCLUDED.last_rx, telecontrol_links.last_rx),
			last_event_at = COALESCE(EXCLUDED.last_event_at, telecontrol_links.last_event_at),
			last_source_time = COALESCE(EXCLUDED.last_source_time, telecontrol_links.last_source_time),
			lag_ms = COALESCE(EXCLUDED.lag_ms, telecontrol_links.lag_ms),
			events = EXCLUDED.events, spool_bytes = EXCLUDED.spool_bytes, info = EXCLUDED.info, updated_at = now()`,
		l.GatewayID, l.Protocol, l.Connected, l.Address, nullTime(l.LastRx), nullTime(l.LastEvent),
		nullTime(l.LastSource), l.LagMs, l.Events, l.SpoolBytes, l.Info)
	return err
}

// SetDiscovery records a discovery's status: requested, running, done, error.
func SetDiscovery(ctx context.Context, db *sql.DB, gatewayID int, protocol, status, errMsg string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO telecontrol_links (gateway_id, protocol, discovery_status, discovery_at, discovery_error)
		VALUES ($1, $2, $3, now(), NULLIF($4, ''))
		ON CONFLICT (gateway_id) DO UPDATE SET discovery_status = EXCLUDED.discovery_status,
			discovery_at = now(), discovery_error = EXCLUDED.discovery_error`,
		gatewayID, protocol, status, errMsg)
	return err
}

// SavePoints replaces the points a discovery found.
func SavePoints(ctx context.Context, db *sql.DB, gatewayID int, points []Point) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM telecontrol_points WHERE gateway_id = $1`, gatewayID); err != nil {
		return err
	}
	for i := range points {
		p := &points[i]
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO telecontrol_points (gateway_id, address, kind, type_name, data_type, value, quality, flags, cause, source_time, seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (gateway_id, address, kind) DO NOTHING`,
			gatewayID, p.Address, p.Kind, p.TypeName, p.DataType, p.Value, p.Quality, p.Flags, p.Cause,
			nullTime(p.SourceTime), p.SeenAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadLink reads a gateway's link; ok is false when the driver wrote none.
func LoadLink(ctx context.Context, db *sql.DB, gatewayID int) (Link, bool, error) {
	var l Link
	var proto, addr, info, disc, discErr sql.NullString
	var connected sql.NullBool
	var events, spool sql.NullInt64
	var lag sql.NullInt64
	err := db.QueryRowContext(ctx, `
		SELECT gateway_id, protocol, connected, address, last_rx, last_event_at, last_source_time, lag_ms,
		       events, spool_bytes, info, discovery_status, discovery_at, discovery_error, updated_at
		FROM telecontrol_links WHERE gateway_id = $1`, gatewayID).Scan(&l.GatewayID, &proto, &connected, &addr,
		&l.LastRx, &l.LastEvent, &l.LastSource, &lag, &events, &spool, &info, &disc, &l.DiscoveryAt, &discErr, &l.UpdatedAt)
	if err == sql.ErrNoRows {
		return l, false, nil
	}
	if err != nil {
		return l, false, err
	}
	l.Protocol, l.Connected, l.Address, l.Info = proto.String, connected.Bool, addr.String, info.String
	l.Events, l.SpoolBytes, l.Discovery, l.DiscoveryEr = events.Int64, spool.Int64, disc.String, discErr.String
	if lag.Valid {
		v := lag.Int64
		l.LagMs = &v
	}
	return l, true, nil
}

// LoadPoints lists the points a discovery found.
func LoadPoints(ctx context.Context, db *sql.DB, gatewayID int) ([]Point, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT address, kind, type_name, data_type, value, quality, flags, cause, source_time, seen_at
		FROM telecontrol_points WHERE gateway_id = $1 ORDER BY kind, address`, gatewayID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Point{}
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.Address, &p.Kind, &p.TypeName, &p.DataType, &p.Value, &p.Quality, &p.Flags, &p.Cause,
			&p.SourceTime, &p.SeenAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
