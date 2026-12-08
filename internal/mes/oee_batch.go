package mes

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// OrdersOEE is the OEE of many orders at once — what SummaryOEE computes
// for one, with the same rules (each order's running stretches, the stops
// of its machine in them, a routing's operations added up) — in a fixed
// number of queries: the events, the operations and the stops of all of
// them are read together. A report of a month lists a thousand orders; one
// summary each was twenty thousand queries.
//
//nolint:gocyclo // read everything once, then the same computation as summary
func (s *Store) OrdersOEE(ctx context.Context, org int, orders []Order) (map[int64]OrderOEE, error) {
	out := map[int64]OrderOEE{}
	if len(orders) == 0 {
		return out, nil
	}
	now := s.now()
	ids := make([]int64, 0, len(orders))
	var routed []int64
	for i := range orders {
		ids = append(ids, orders[i].ID)
		if orders[i].Operations > 0 {
			routed = append(routed, orders[i].ID)
		}
	}
	// The orders' own running stretches.
	status := map[int64][]StatusChange{}
	rows, err := s.DB.QueryContext(ctx, `SELECT order_id, to_status, at FROM order_events
		WHERE org_id = $1 AND order_id = ANY($2) AND kind = 'status' ORDER BY order_id, at, id`, org, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var to string
		var at time.Time
		if err = rows.Scan(&id, &to, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		status[id] = append(status[id], StatusChange{To: to, At: unix(at)})
	}
	_ = rows.Close()
	ivs := map[int64][]Interval{}
	for id, ev := range status {
		ivs[id] = ActiveIntervals(ev, unix(now))
	}
	// The operations of the routings and their running stretches.
	ops := map[int64][]Operation{}
	opIvs := map[int64][]Interval{}
	if len(routed) > 0 {
		list, err := s.queryOperations(ctx, s.DB, `WHERE op.order_id = ANY($1) AND op.org_id = $2 ORDER BY op.order_id, op.position`,
			pq.Array(routed), org)
		if err != nil {
			return nil, err
		}
		for i := range list {
			ops[list[i].OrderID] = append(ops[list[i].OrderID], list[i])
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT operation_id, to_status, at FROM order_events
			WHERE org_id = $1 AND order_id = ANY($2) AND kind = 'operation' AND operation_id IS NOT NULL ORDER BY at, id`, org, pq.Array(routed))
		if err != nil {
			return nil, err
		}
		ev := map[int64][]StatusChange{}
		for rows.Next() {
			var id int64
			var to string
			var at time.Time
			if err = rows.Scan(&id, &to, &at); err != nil {
				_ = rows.Close()
				return nil, err
			}
			ev[id] = append(ev[id], StatusChange{To: to, At: unix(at)})
		}
		_ = rows.Close()
		for id, list := range ev {
			opIvs[id] = ActiveIntervals(list, unix(now))
		}
	}
	// The stops of every machine involved over the whole span.
	machines := map[int]bool{}
	var lo, hi float64
	span := func(list []Interval, asset *int) {
		if asset == nil || len(list) == 0 {
			return
		}
		machines[*asset] = true
		if lo == 0 || list[0].From < lo {
			lo = list[0].From
		}
		if e := list[len(list)-1].To; e > hi {
			hi = e
		}
	}
	for i := range orders {
		o := &orders[i]
		if o.Operations > 0 {
			for j := range ops[o.ID] {
				span(opIvs[ops[o.ID][j].ID], ops[o.ID][j].AssetID)
			}
		} else {
			span(ivs[o.ID], o.AssetID)
		}
	}
	type stop struct {
		from, to float64
		planned  bool // a reason of category planned
		inShift  bool // planned_time: within a shift
	}
	stops := map[int][]stop{}
	if len(machines) > 0 {
		list := make([]int, 0, len(machines))
		for m := range machines {
			list = append(list, m)
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT e.asset_id, e.start_at, e.end_at, COALESCE(r.category, '') = $5, e.planned_time
			FROM downtime_events e LEFT JOIN downtime_reasons r ON r.id = e.reason_id
			WHERE e.org_id = $1 AND e.asset_id = ANY($2) AND COALESCE(e.end_at, 'infinity'::timestamptz) > $3 AND e.start_at < $4`,
			org, pq.Array(list), fromUnix(lo), fromUnix(hi), CategoryPlanned)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a int
			var st time.Time
			var end sql.NullTime
			var x stop
			if err = rows.Scan(&a, &st, &end, &x.planned, &x.inShift); err != nil {
				_ = rows.Close()
				return nil, err
			}
			x.from, x.to = unix(st), unix(now)
			if end.Valid {
				x.to = unix(end.Time)
			}
			stops[a] = append(stops[a], x)
		}
		_ = rows.Close()
	}
	// The stops of a machine inside the given stretches: planned and
	// unplanned seconds (onlyShift: the stops within a shift, as an order's
	// own list of stops reads them).
	lost := func(asset *int, list []Interval, onlyShift bool) (planned, unplanned float64) {
		if asset == nil || len(list) == 0 {
			return 0, 0
		}
		for _, x := range stops[*asset] {
			if onlyShift && !x.inShift {
				continue
			}
			var in float64
			for _, iv := range list {
				in += Overlap(Interval{From: x.from, To: x.to}, iv)
			}
			if in <= 0 {
				continue
			}
			if x.planned {
				planned += in
			} else {
				unplanned += in
			}
		}
		return planned, unplanned
	}
	for i := range orders {
		o := &orders[i]
		q := Quantities{Good: o.Good, Scrap: o.Scrap, Total: o.Good + o.Scrap}
		if o.Operations > 0 && len(ops[o.ID]) > 0 {
			sums := make([]OperationSummary, 0, len(ops[o.ID]))
			for j := range ops[o.ID] {
				op := &ops[o.ID][j]
				sum := OperationSummary{Operation: *op}
				for _, iv := range opIvs[op.ID] {
					sum.ActiveSeconds += iv.To - iv.From
				}
				planned, unplanned := lost(op.AssetID, opIvs[op.ID], false)
				sum.OEE = ComputeOrderOEE(sum.ActiveSeconds, planned, unplanned, op.RunS,
					Quantities{Good: op.Good, Scrap: op.Scrap, Total: op.Good + op.Scrap})
				sums = append(sums, sum)
			}
			out[o.ID] = routingOEE(sums, q)
			continue
		}
		var active float64
		for _, iv := range ivs[o.ID] {
			active += iv.To - iv.From
		}
		planned, unplanned := lost(o.AssetID, ivs[o.ID], true)
		out[o.ID] = ComputeOrderOEE(active, planned, unplanned, o.IdealCycleS, q)
	}
	return out, nil
}
