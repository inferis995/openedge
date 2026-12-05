package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// Trend recovery. A controller keeps its own history in Trend Log objects
// whether a supervisor reads it or not. When a device answers again after an
// outage (of the device, the network or this driver), the records its trend
// logs kept of the tags' points between the last value stored and the moment
// it answered go into tag_history, with their own time stamps: the hole in
// the history fills from the device's memory instead of staying a hole.
//
// Only the hole: records at or before the last value stored are not read,
// and those from the moment the device answered on are left to the polling,
// so nothing is stored twice.

const (
	trendSource       = "bacnet_trendlog"
	trendPage         = 200         // records asked per ReadRange
	trendMaxRecords   = 20000       // per log and recovery
	trendListMaxAge   = time.Hour   // the device's trend logs are listed again after this
	trendMinHole      = time.Second // below this, no record can be missing
	trendRecoveryTime = 10 * time.Minute
)

type trendLog struct {
	obj      bacnet.ObjectID
	name     string
	ref      bacnet.LogReference
	interval float64 // seconds; 0 when not known
}

type trendSync struct {
	d *Driver

	mu      sync.Mutex
	logs    map[uint32][]trendLog // by device
	listed  map[uint32]time.Time
	running map[uint32]bool
}

func newTrendSync(d *Driver) *trendSync {
	return &trendSync{d: d, logs: map[uint32][]trendLog{}, listed: map[uint32]time.Time{}, running: map[uint32]bool{}}
}

// deviceBack is called when a device answers after not answering (or for
// the first time since the driver started); until is the moment it did.
func (t *trendSync) deviceBack(inst uint32, until time.Time) {
	cfg := t.d.cfg()
	if cfg == nil || !cfg.BACnet.TrendRecovery {
		return
	}
	t.mu.Lock()
	if t.running[inst] {
		t.mu.Unlock()
		return
	}
	t.running[inst] = true
	t.mu.Unlock()
	go func() {
		defer func() {
			t.mu.Lock()
			delete(t.running, inst)
			t.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), trendRecoveryTime)
		defer cancel()
		n, err := t.recover(ctx, inst, until, cfg.BACnet.TrendRecoveryMax)
		switch {
		case err != nil:
			log.Printf("%s trend recovery of device %d: %v", logPrefix, inst, err)
		case n > 0:
			log.Printf("%s device %d: %d values recovered from its trend logs", logPrefix, inst, n)
		}
	}()
}

// recover fills the holes of the device's tags from its trend logs.
func (t *trendSync) recover(ctx context.Context, inst uint32, until time.Time, maxAge time.Duration) (int, error) {
	c, addr, err := t.d.scheduleDevice(ctx, inst)
	if err != nil {
		return 0, err
	}
	logs, err := t.deviceLogs(ctx, c, addr, inst)
	if err != nil {
		return 0, err
	}
	if len(logs) == 0 {
		return 0, nil
	}
	total := 0
	for _, tl := range logs {
		tag := t.tagFor(inst, &tl)
		if tag == nil {
			t.saveLog(ctx, inst, &tl, nil, &recovery{})
			continue
		}
		rec := t.recoverLog(ctx, c, addr, &tl, tag, until, maxAge)
		t.saveLog(ctx, inst, &tl, tag, &rec)
		total += rec.stored
	}
	return total, nil
}

// tagFor is the tag that reads what the trend log records, or nil.
func (t *trendSync) tagFor(inst uint32, tl *trendLog) *models.Tag {
	if tl.ref.Device != nil && tl.ref.Device.Instance != inst {
		return nil // it logs another device's point
	}
	t.d.net.mu.Lock()
	defer t.d.net.mu.Unlock()
	for _, p := range t.d.net.byDevice[inst] {
		if p.err != nil || p.ref.Object != tl.ref.Object || p.ref.Property != tl.ref.Property {
			continue
		}
		if (p.ref.Index == nil) != (tl.ref.Index == nil) || p.ref.Index != nil && *p.ref.Index != *tl.ref.Index {
			continue
		}
		return p.tag
	}
	return nil
}

// deviceLogs lists the device's trend logs and what each records, again
// once trendListMaxAge has passed.
func (t *trendSync) deviceLogs(ctx context.Context, c *bacnet.Client, addr bacnet.Address, inst uint32) ([]trendLog, error) {
	t.mu.Lock()
	logs, at := t.logs[inst], t.listed[inst]
	t.mu.Unlock()
	if !at.IsZero() && time.Since(at) < trendListMaxAge {
		return logs, nil
	}
	t.d.net.mu.Lock()
	st := t.d.net.devices[inst]
	var dev bacnet.Device
	if st != nil {
		dev = st.dev
	}
	t.d.net.mu.Unlock()
	if st == nil {
		return nil, fmt.Errorf("device %d is not known", inst)
	}
	list, err := c.ObjectList(ctx, dev)
	if err != nil {
		return nil, err
	}
	logs = logs[:0:0]
	for _, o := range list {
		if o.Type != bacnet.ObjectTrendLog {
			continue
		}
		raw, rerr := c.ReadPropertyRaw(ctx, addr, o, bacnet.PropLogDeviceObjectProperty)
		if rerr != nil {
			continue // logs nothing (or not a property it shows)
		}
		ref, rerr := bacnet.DecodeLogReference(raw)
		if rerr != nil {
			continue
		}
		tl := trendLog{obj: o, ref: ref}
		if name, nerr := c.ReadProperty(ctx, addr, o, bacnet.PropObjectName, nil); nerr == nil {
			tl.name = text(name)
		}
		if v, ierr := c.ReadProperty(ctx, addr, o, bacnet.PropLogInterval, nil); ierr == nil {
			if u, ok := v.(uint64); ok {
				tl.interval = float64(u) / 100 // hundredths of a second
			}
		}
		logs = append(logs, tl)
	}
	t.mu.Lock()
	t.logs[inst], t.listed[inst] = logs, time.Now()
	t.mu.Unlock()
	return logs, nil
}

type recovery struct {
	from, to time.Time
	stored   int
	err      error
	done     bool
}

// recoverLog reads the records of one log in the hole of its tag and stores
// them.
func (t *trendSync) recoverLog(ctx context.Context, c *bacnet.Client, addr bacnet.Address, tl *trendLog, tag *models.Tag,
	until time.Time, maxAge time.Duration) recovery {
	rec := recovery{to: until, done: true}
	if !tag.Historize {
		return rec
	}
	from, err := t.lastStored(ctx, tag.ID, until)
	if err != nil {
		rec.err = err
		return rec
	}
	if floor := until.Add(-maxAge); from.Before(floor) {
		from = floor
	}
	rec.from = from
	// A hole shorter than the log's interval holds no record: nothing to ask.
	minHole := trendMinHole
	if iv := time.Duration(tl.interval * float64(time.Second)); iv > minHole {
		minHole = iv
	}
	if until.Sub(from) < minHole {
		return rec
	}
	records, err := readLogSince(ctx, c, addr, tl.obj, from, until)
	if err != nil {
		rec.err = err
		return rec
	}
	times, values := historyRows(records, tag, from, until)
	if len(times) == 0 {
		return rec
	}
	if _, err := t.d.database.ExecContext(ctx, `
		INSERT INTO tag_history (time, tag_id, value, source)
		SELECT r.t, $2, r.v, $4 FROM unnest($1::timestamptz[], $3::float8[]) AS r(t, v)`,
		pq.Array(times), tag.ID, pq.Array(values), trendSource); err != nil {
		rec.err = err
		return rec
	}
	rec.stored = len(times)
	return rec
}

// lastStored is the time of the tag's last value stored before until, or
// the zero time.
func (t *trendSync) lastStored(ctx context.Context, tagID int, until time.Time) (time.Time, error) {
	var last sql.NullTime
	err := t.d.database.QueryRowContext(ctx, `SELECT max(time) FROM tag_history
		WHERE tag_id = $1 AND value IS NOT NULL AND time < $2`, tagID, until).Scan(&last)
	if err != nil {
		return time.Time{}, err
	}
	return last.Time, nil
}

// readLogSince reads a log's records stamped after from, until one is at
// until or later, or the log ends.
func readLogSince(ctx context.Context, c *bacnet.Client, addr bacnet.Address, obj bacnet.ObjectID, from, until time.Time) ([]bacnet.LogRecord, error) {
	var out []bacnet.LogRecord
	res, err := c.ReadRangeByTime(ctx, addr, obj, from, trendPage, time.Local)
	for err == nil {
		out = append(out, res.Records...)
		n := len(res.Records)
		if n == 0 || len(out) >= trendMaxRecords || res.Records[n-1].At(time.Local).After(until) ||
			(!res.MoreItems && n < trendPage) {
			return out, nil
		}
		last := res.Records[n-1]
		if res.HasFirstSequence {
			res, err = c.ReadRangeBySequence(ctx, addr, obj, last.SequenceHint+1, trendPage)
		} else {
			res, err = c.ReadRangeByTime(ctx, addr, obj, last.At(time.Local), trendPage, time.Local)
		}
	}
	if len(out) > 0 {
		return out, nil // what was read before the error still counts
	}
	return nil, err
}

// historyRows are the records' readings stamped strictly between from and
// until, in the tag's engineering units.
func historyRows(records []bacnet.LogRecord, tag *models.Tag, from, until time.Time) ([]time.Time, []float64) {
	var times []time.Time
	var values []float64
	sc := scaling.FromTag(tag)
	seen := map[int64]bool{}
	for i := range records {
		r := &records[i]
		at := r.At(time.Local)
		if !r.IsValue() || at.IsZero() || !at.After(from) || !at.Before(until) || seen[at.UnixNano()] {
			continue
		}
		v, err := tagValue(r.Value, tag.DataType)
		if err != nil {
			continue
		}
		f, ok := floatOf(scaling.Apply(v, sc))
		if !ok {
			continue
		}
		seen[at.UnixNano()] = true
		times = append(times, at)
		values = append(values, f)
	}
	return times, values
}

func floatOf(v interface{}) (float64, bool) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	case int:
		f = float64(x)
	case int32:
		f = float64(x)
	case int64:
		f = float64(x)
	case uint32:
		f = float64(x)
	case uint64:
		f = float64(x)
	case bool:
		if x {
			f = 1
		}
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

// saveLog records the log, its tag and the last recovery in
// bacnet_trendlogs.
func (t *trendSync) saveLog(ctx context.Context, inst uint32, tl *trendLog, tag *models.Tag, rec *recovery) {
	var tagID interface{}
	if tag != nil {
		tagID = tag.ID
	}
	// As a tag code names it: AI:1/present-value.
	logged := fmt.Sprintf("%s:%d/%s", bacnet.ObjectTypeAbbrev(tl.ref.Object.Type), tl.ref.Object.Instance,
		bacnet.PropertyName(tl.ref.Property))
	if tl.ref.Index != nil {
		logged += fmt.Sprintf("[%d]", *tl.ref.Index)
	}
	if tl.ref.Device != nil && tl.ref.Device.Instance != inst {
		logged = fmt.Sprintf("%d/%s", tl.ref.Device.Instance, logged)
	}
	errText := ""
	if rec.err != nil {
		errText = rec.err.Error()
	}
	var interval interface{}
	if tl.interval > 0 {
		interval = tl.interval
	}
	if _, err := t.d.database.ExecContext(ctx, `
		INSERT INTO bacnet_trendlogs (gateway_id, device_instance, object_instance, name, logged, tag_id, log_interval_s, read_at,
			recovered_at, recovered_from, recovered_to, recovered, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(),
			CASE WHEN $8 THEN now() END, $9, $10, $11, NULLIF($12, ''))
		ON CONFLICT (gateway_id, device_instance, object_instance) DO UPDATE SET
			name = EXCLUDED.name, logged = EXCLUDED.logged, tag_id = EXCLUDED.tag_id,
			log_interval_s = EXCLUDED.log_interval_s, read_at = now(),
			recovered_at = COALESCE(EXCLUDED.recovered_at, bacnet_trendlogs.recovered_at),
			recovered_from = COALESCE(EXCLUDED.recovered_from, bacnet_trendlogs.recovered_from),
			recovered_to = COALESCE(EXCLUDED.recovered_to, bacnet_trendlogs.recovered_to),
			recovered = CASE WHEN $8 THEN EXCLUDED.recovered ELSE bacnet_trendlogs.recovered END,
			error = EXCLUDED.error`,
		t.d.gatewayID, int64(inst), int64(tl.obj.Instance), tl.name, logged, tagID, interval,
		rec.done, nullTime(rec.from), nullTime(rec.to), rec.stored, errText); err != nil {
		log.Printf("%s saving trend log %s: %v", logPrefix, tl.obj, err)
	}
}

func nullTime(t time.Time) interface{} {
	if t.IsZero() {
		return nil
	}
	return t
}
