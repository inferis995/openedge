package soe

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// ErrNotFound: the tag is not of the organization.
var ErrNotFound = errors.New("not found")

// MaxEvents is the most events one query answers.
const MaxEvents = 10000

// Filter narrows the sequence.
type Filter struct {
	From, To  time.Time
	SiteID    int
	AreaID    int
	GatewayID int
	TagIDs    []int
	// Alarms: the alarms' transitions too (raise, clear, acknowledgement).
	Alarms bool
	Limit  int
}

const placeWhere = ` JOIN tags t ON t.id = x.tag_id JOIN gateways g ON g.id = t.gateway_id
	JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id`

// Query reads the organization's events in the window, ordered (Sort); the
// caller marks the bursts (Mark).
func Query(ctx context.Context, db *sql.DB, org int, f *Filter) ([]Event, error) {
	limit := f.Limit
	if limit <= 0 || limit > MaxEvents {
		limit = MaxEvents
	}
	args := []interface{}{org, f.From, f.To}
	place := ""
	addPlace := func(cond string, v interface{}) {
		args = append(args, v)
		place += " AND " + strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args)))
	}
	if f.SiteID > 0 {
		addPlace("s.id = ?", f.SiteID)
	}
	if f.AreaID > 0 {
		addPlace("a.id = ?", f.AreaID)
	}
	if f.GatewayID > 0 {
		addPlace("g.id = ?", f.GatewayID)
	}
	if len(f.TagIDs) > 0 {
		addPlace("t.id = ANY(?)", pq.Array(f.TagIDs))
	}
	cols := `COALESCE(t.alias, ''), s.id, s.name, a.name, g.name, COALESCE(g.driver_type, '')`
	q := `SELECT x.id, 'state', x.tag_id, ` + cols + `, x.ts, x.ts_source, x.received_at, x.value, COALESCE(x.prev_value, ''), x.quality,
			'', '', ''
		FROM soe_events x` + placeWhere + `
		WHERE x.org_id = $1 AND s.org_id = $1 AND x.ts >= $2 AND x.ts < $3` + place
	if f.Alarms {
		// The alarms are timed when the platform raised them: never the device's time.
		for _, tr := range []struct{ col, name string }{{"x.trigger_time", "raise"}, {"x.clear_time", "clear"}, {"x.ack_time", "ack"}} {
			q += `
		UNION ALL
		SELECT x.id, 'alarm', x.tag_id, ` + cols + `, ` + tr.col + `, false, ` + tr.col + `, '', '', 0,
			'` + tr.name + `', x.severity, COALESCE(x.message, '')
		FROM alarm_events x` + placeWhere + `
		WHERE s.org_id = $1 AND ` + tr.col + ` >= $2 AND ` + tr.col + ` < $3
			AND x.trigger_time >= $2::timestamptz - INTERVAL '30 days'` + place
		}
	}
	q += ` ORDER BY 10, 12, 1 LIMIT ` + strconv.Itoa(limit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Kind, &e.TagID, &e.Tag, &e.SiteID, &e.Site, &e.Area, &e.Gateway, &e.Protocol,
			&e.Ts, &e.TsSource, &e.Received, &e.Value, &e.Previous, &e.Quality, &e.Transition, &e.Severity, &e.Message); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	Sort(out)
	return out, nil
}

// Tag is a tag as the SOE settings list it.
type Tag struct {
	ID       int    `json:"id"`
	Alias    string `json:"alias"`
	Code     string `json:"code"`
	DataType string `json:"data_type"`
	Gateway  string `json:"gateway"`
	Protocol string `json:"protocol"`
	Site     string `json:"site"`
	SOE      bool   `json:"soe"`
	// SourceTime: the protocol forwards the device's time stamp.
	SourceTime bool `json:"source_time"`
}

// SourceTimeProtocols are the drivers that forward the device's time stamp
// (the payload's sts). The others are timed on arrival.
var SourceTimeProtocols = map[string]bool{"iec104": true, "dnp3": true, "opcua": true}

// Tags lists the organization's tags with their soe flag (only the flagged
// ones when flagged).
func Tags(ctx context.Context, db *sql.DB, org int, flagged bool) ([]Tag, error) {
	q := `SELECT t.id, COALESCE(t.alias, ''), COALESCE(t.code, ''), COALESCE(t.data_type, ''), g.name, COALESCE(g.driver_type, ''), s.name, t.soe
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1`
	if flagged {
		q += ` AND t.soe`
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY s.name, g.name, t.alias LIMIT 20000`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Alias, &t.Code, &t.DataType, &t.Gateway, &t.Protocol, &t.Site, &t.SOE); err != nil {
			return nil, err
		}
		t.SourceTime = SourceTimeProtocols[t.Protocol]
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetFlag flags (or unflags) a tag of the organization as soe.
func SetFlag(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, org, tagID int, on bool) error {
	res, err := db.ExecContext(ctx, `UPDATE tags SET soe = $3 WHERE id = $2 AND gateway_id IN (
		SELECT g.id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1)`, org, tagID, on)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TimeText is an event's time at microsecond resolution in loc.
func TimeText(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Format("2006-01-02 15:04:05.000000")
}

func what(e *Event) string {
	if e.Kind == KindAlarm {
		s := e.Transition + " " + e.Severity
		if e.Message != "" {
			s += ": " + e.Message
		}
		return s
	}
	if e.Previous != "" {
		return e.Previous + " → " + e.Value
	}
	return e.Value
}

// WriteCSV writes the sequence as CSV.
func WriteCSV(w io.Writer, list []Event, loc *time.Location) error {
	cw := csvsafe.NewWriter(w)
	if err := cw.Write([]string{"burst", "first_out", "ts", "time_source", "delta_ms", "received_at", "kind", "site", "area", "gateway",
		"protocol", "tag_id", "tag", "event", "value", "previous", "quality"}); err != nil {
		return err
	}
	for i := range list {
		e := &list[i]
		src := "received"
		if e.TsSource {
			src = "device"
		}
		if err := cw.Write([]string{strconv.Itoa(e.Burst), strconv.FormatBool(e.FirstOut), TimeText(e.Ts, loc), src,
			strconv.FormatFloat(float64(e.DeltaUs)/1000, 'f', 3, 64), TimeText(e.Received, loc), e.Kind, e.Site, e.Area, e.Gateway,
			e.Protocol, strconv.Itoa(e.TagID), e.Tag, what(e), e.Value, e.Previous, strconv.Itoa(e.Quality)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Block is the sequence as a report block (the PDF export).
func Block(list []Event, loc *time.Location, lang string, truncated bool) reports.Block {
	word := func(it, en string) string {
		if lang == "en" {
			return en
		}
		return it
	}
	t := reports.Table{Text: true, Wrap: true, Columns: []string{word("Raffica", "Burst"), word("Ora (µs)", "Time (µs)"), word("Fonte ora", "Time source"),
		"Δ ms", word("Sito / gateway", "Site / gateway"), "Tag", word("Evento", "Event")}}
	for i := range list {
		e := &list[i]
		b := strconv.Itoa(e.Burst)
		if e.FirstOut {
			b += " ★ " + word("primo", "first-out")
		}
		src := word("arrivo", "received")
		if e.TsSource {
			src = word("dispositivo", "device")
		}
		t.Rows = append(t.Rows, []reports.Cell{{Text: b}, {Text: TimeText(e.Ts, loc)}, {Text: src},
			{Text: strconv.FormatFloat(float64(e.DeltaUs)/1000, 'f', 3, 64)}, {Text: e.Site + " / " + e.Gateway}, {Text: e.Tag}, {Text: what(e)}})
	}
	blk := reports.Block{Type: "soe", Title: word("Sequenza eventi", "Sequence of events"), Tables: []reports.Table{t},
		Text: word("★ primo evento di ogni raffica (first-out). Fonte ora «arrivo»: il protocollo non fornisce l'ora del dispositivo, l'ordine è quello di arrivo.",
			"★ first event of each burst (first-out). Time source \"received\": the protocol gives no device time, the order is the arrival order.")}
	if truncated {
		blk.Text += word(" Elenco troncato: restringere la finestra.", " List truncated: narrow the window.")
	}
	return blk
}
