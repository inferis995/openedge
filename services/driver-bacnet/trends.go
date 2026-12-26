package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Trend recovery. A controller records its own points in Trend Log objects,
// whether anybody reads them or not. When a device answers again, what they
// kept of the tags' points between the last value stored and that moment goes
// into the history, with the device's own times.
//
// Records are looked for in that hole alone, and one whose time the history
// has already is not stored again: it can be done over and over.

const (
	trendSource = "bacnet_trendlog"
	trendPage   = 200 // records asked for at a time
	// trendsKept is how long the list of a device's trend logs is good.
	trendsKept = time.Hour
	// A recovery the device interrupts goes on after holePause, holeTries
	// times in all.
	holePause = time.Minute
	holeTries = 5
)

// trendLog is one of a device's, and what it records.
type trendLog struct {
	obj      bacnet.ObjectID
	name     string
	ref      bacnet.LogReference
	interval time.Duration // 0: not known, or at each change
}

// recovery is what became of the hole of a tag.
type recovery struct {
	from, to time.Time
	stored   int
	err      error
}

// fillHole recovers, in the background, what a device recorded until it
// answered.
func (n *network) fillHole(d *device, until time.Time) {
	if !n.cfg.TrendRecovery || n.r.DB == nil {
		return
	}
	n.spawn("the trend logs", func() {
		for try := 1; ; try++ {
			stored, err := n.recoverTrends(d, until)
			if stored > 0 {
				log.Printf("device %d: %d values recovered from its trend logs", d.id, stored)
			}
			if err == nil || n.ctx.Err() != nil {
				return
			}
			log.Printf("the trend logs of device %d (%d of %d): %v", d.id, try, holeTries, err)
			if try == holeTries {
				return
			}
			select {
			case <-time.After(holePause):
			case <-n.ctx.Done():
				return
			}
		}
	})
}

func (n *network) recoverTrends(d *device, until time.Time) (stored int, err error) {
	logs, err := n.trendLogs(d)
	if err != nil {
		return 0, err
	}
	for i := range logs {
		tl := &logs[i]
		tag := n.logged(d, &tl.ref)
		rec := recovery{to: until}
		if tag != nil && tag.Historize {
			n.recoverLog(d, tl, tag, &rec)
		}
		n.saveLog(d, tl, tag, &rec)
		stored += rec.stored
		if err == nil && rec.err != nil {
			err = fmt.Errorf("%s: %w", tl.obj, rec.err)
		}
	}
	return stored, err
}

// logged is the tag that reads what a trend log records, or nil.
func (n *network) logged(d *device, ref *bacnet.LogReference) *models.Tag {
	if ref.Device != nil && ref.Device.Instance != d.id {
		return nil // a point of another device
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, p := range n.view.byObject[object{d.id, ref.Object}] {
		same := p.ref.Index == ref.Index || p.ref.Index != nil && ref.Index != nil && *p.ref.Index == *ref.Index
		if p.ref.Property == ref.Property && same {
			return p.tag
		}
	}
	return nil
}

// trendLogs lists the trend logs of a device and what each records.
func (n *network) trendLogs(d *device) ([]trendLog, error) {
	n.mu.Lock()
	c, dev, logs, fresh := n.client, d.dev, d.trends, time.Since(d.trendsAt) < trendsKept
	n.mu.Unlock()
	if fresh {
		return logs, nil
	}
	list, err := c.ObjectList(n.ctx, dev)
	if err != nil {
		return nil, err
	}
	logs = nil
	for _, o := range list {
		if o.Type != bacnet.ObjectTrendLog {
			continue
		}
		raw, err := c.ReadPropertyRaw(n.ctx, dev.Addr, o, bacnet.PropLogDeviceObjectProperty)
		if errors.Is(err, bacnet.ErrTimeout) || n.ctx.Err() != nil {
			return nil, err
		}
		tl := trendLog{obj: o}
		if err == nil {
			tl.ref, err = bacnet.DecodeLogReference(raw)
		}
		if err != nil {
			continue // it records nothing, or does not say what
		}
		res, err := c.Read(n.ctx, dev, bacnet.NewPlan(dev, []bacnet.PointRef{{Object: o, Property: bacnet.PropObjectName}, {Object: o, Property: bacnet.PropLogInterval}}))
		if err != nil {
			return nil, err
		}
		tl.name = text(res[0].Value)
		hundredths, _ := res[1].Value.(uint64)
		tl.interval = time.Duration(hundredths) * 10 * time.Millisecond
		logs = append(logs, tl)
	}
	n.mu.Lock()
	d.trends, d.trendsAt = logs, time.Now()
	n.mu.Unlock()
	return logs, nil
}

// recoverLog stores the records of a log that are in the hole of its tag, a
// page at a time: what is stored of a log that was interrupted stays, and the
// next try goes on from there.
func (n *network) recoverLog(d *device, tl *trendLog, tag *models.Tag, rec *recovery) {
	var last sql.NullTime
	if rec.err = n.r.DB.QueryRowContext(n.ctx, `SELECT max(time) FROM tag_history WHERE tag_id = $1 AND value IS NOT NULL AND time < $2`,
		tag.ID, rec.to).Scan(&last); rec.err != nil {
		return
	}
	rec.from = last.Time
	if floor := rec.to.Add(-n.cfg.TrendRecoveryMax); rec.from.Before(floor) {
		rec.from = floor
	}
	if rec.to.Sub(rec.from) < max(time.Second, tl.interval) {
		return // no record can be missing
	}
	c, dev := n.clientAnd(d)
	zone := n.zone(d.id)
	since, page := rec.from, int32(trendPage)
	var next uint32
	bySequence := false
	for {
		var res *bacnet.RangeResult
		if bySequence {
			res, rec.err = c.ReadRangeBySequence(n.ctx, dev.Addr, tl.obj, next, page)
		} else {
			res, rec.err = c.ReadRangeByTime(n.ctx, dev.Addr, tl.obj, since, page, zone)
		}
		if bacnet.IsTooBig(rec.err) && page > 1 {
			page /= 2
			continue
		}
		if rec.err != nil || len(res.Records) == 0 {
			return
		}
		stored, err := n.store(tag, res.Records, rec, zone)
		if rec.stored += stored; err != nil {
			rec.err = err
			return
		}
		end := &res.Records[len(res.Records)-1]
		at := end.At(zone)
		switch {
		case res.LastItem, !res.MoreItems && len(res.Records) < int(page), !at.Before(rec.to):
			return
		case res.HasFirstSequence && (!bySequence || end.SequenceHint >= next):
			bySequence, next = true, end.SequenceHint+1
		case !bySequence && at.After(since):
			since = at
		default:
			rec.err = errors.New("the device gives the same records again and again")
			return
		}
	}
}

// store puts the readings of some records in the history.
func (n *network) store(tag *models.Tag, records []bacnet.LogRecord, rec *recovery, zone *time.Location) (int, error) {
	times, values := historyRows(records, tag, rec.from, rec.to, zone)
	if len(times) == 0 {
		return 0, nil
	}
	res, err := n.r.DB.ExecContext(n.ctx, `
		INSERT INTO tag_history (time, tag_id, value, source)
		SELECT r.t, $2, r.v, $4 FROM unnest($1::timestamptz[], $3::float8[]) AS r(t, v)
		WHERE NOT EXISTS (SELECT 1 FROM tag_history h WHERE h.tag_id = $2 AND h.time = r.t)`,
		pq.Array(times), tag.ID, pq.Array(values), trendSource)
	if err != nil {
		return 0, err
	}
	stored, err := res.RowsAffected()
	return int(stored), err
}

// historyRows are the readings of the records strictly between from and to, in
// the tag's units, one for each time.
func historyRows(records []bacnet.LogRecord, tag *models.Tag, from, to time.Time, zone *time.Location) (times []time.Time, values []float64) {
	seen := map[time.Time]bool{}
	for i := range records {
		r := &records[i]
		at := r.At(zone)
		if !r.IsValue() || bacnet.StatusFlagsOf(r.StatusFlags).Fault || !at.After(from) || !at.Before(to) || seen[at] {
			continue
		}
		v, err := bacnet.Plain(r.Value)
		if err != nil {
			continue
		}
		if f, ok := fielddriver.Number(v, tag); ok {
			seen[at] = true
			times, values = append(times, at), append(values, f)
		}
	}
	return times, values
}

// saveLog keeps what a trend log records and how its last recovery went.
func (n *network) saveLog(d *device, tl *trendLog, tag *models.Tag, rec *recovery) {
	of := bacnet.PointRef{Device: bacnet.NoDevice, Object: tl.ref.Object, Property: tl.ref.Property, Index: tl.ref.Index}
	if tl.ref.Device != nil && tl.ref.Device.Instance != d.id {
		of.Device = tl.ref.Device.Instance
	}
	logged := of.Code()
	if of.Property == bacnet.PropPresentValue {
		logged += "/" + bacnet.PropertyName(of.Property)
	}
	var tagID, interval, from interface{}
	if tag != nil {
		tagID = tag.ID
	}
	if tl.interval > 0 {
		interval = tl.interval.Seconds()
	}
	if !rec.from.IsZero() {
		from = rec.from
	}
	failure := ""
	if rec.err != nil {
		failure = rec.err.Error()
	}
	if _, err := n.r.DB.ExecContext(n.ctx, `
		INSERT INTO bacnet_trendlogs AS t (gateway_id, device_instance, object_instance, name, logged, tag_id, log_interval_s, read_at,
			recovered_at, recovered_from, recovered_to, recovered, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), CASE WHEN $8::timestamptz IS NOT NULL THEN now() END, $8,
			CASE WHEN $8::timestamptz IS NOT NULL THEN $9::timestamptz END, $10, NULLIF($11, ''))
		ON CONFLICT (gateway_id, device_instance, object_instance) DO UPDATE SET
			name = EXCLUDED.name, logged = EXCLUDED.logged, tag_id = EXCLUDED.tag_id, log_interval_s = EXCLUDED.log_interval_s,
			read_at = now(), error = EXCLUDED.error,
			recovered_at = COALESCE(EXCLUDED.recovered_at, t.recovered_at), recovered_from = COALESCE(EXCLUDED.recovered_from, t.recovered_from),
			recovered_to = COALESCE(EXCLUDED.recovered_to, t.recovered_to),
			recovered = CASE WHEN EXCLUDED.recovered_at IS NULL THEN t.recovered ELSE EXCLUDED.recovered END`,
		n.r.GatewayID, d.id, tl.obj.Instance, tl.name, logged, tagID, interval, from, rec.to, rec.stored, failure); err != nil {
		log.Printf("trend log %s of device %d: %v", tl.obj, d.id, err)
	}
}
