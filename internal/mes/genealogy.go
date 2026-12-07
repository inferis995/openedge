package mes

import "sort"

// Lot genealogy is a bipartite graph: a lot consumed by an order (lot →
// order) and a lot produced by an order (order → lot). Tracing forward from
// a raw material lot finds every order that used it and everything those
// orders made, and so on; tracing backward from a finished lot finds the
// orders that made it and every lot they consumed.

// Link kinds.
const (
	LinkConsumed = "consumed"
	LinkProduced = "produced"
)

// Link is one edge of the genealogy.
type Link struct {
	Kind     string  `json:"kind"`
	LotID    int64   `json:"lot_id"`
	OrderID  int64   `json:"order_id"`
	Quantity float64 `json:"quantity"`
}

// Direction of a trace.
const (
	Forward  = "forward"  // where did this lot go
	Backward = "backward" // what is this lot made of
)

// TraceResult is what a walk reached, with the depth (in edges) at which each
// lot and order was first reached and the links it crossed.
type TraceResult struct {
	Lots   map[int64]int
	Orders map[int64]int
	Links  []Link
}

// Trace walks the genealogy from a lot in one direction, up to maxDepth
// edges (0: no limit). Cycles (a lot reworked into itself) end the walk
// where it has been already.
func Trace(links []Link, start int64, dir string, maxDepth int) TraceResult {
	byLot := map[int64][]Link{}
	byOrder := map[int64][]Link{}
	for _, l := range links {
		byLot[l.LotID] = append(byLot[l.LotID], l)
		byOrder[l.OrderID] = append(byOrder[l.OrderID], l)
	}
	res := TraceResult{Lots: map[int64]int{start: 0}, Orders: map[int64]int{}}
	// From a lot, forward follows "consumed" to orders; backward follows
	// "produced" to the orders that made it. From an order, forward follows
	// "produced" to lots; backward follows "consumed" to lots.
	lotEdge, orderEdge := LinkConsumed, LinkProduced
	if dir == Backward {
		lotEdge, orderEdge = LinkProduced, LinkConsumed
	}
	type node struct {
		lot   bool
		id    int64
		depth int
	}
	queue := []node{{lot: true, id: start}}
	seenLink := map[Link]bool{}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if maxDepth > 0 && n.depth >= maxDepth {
			continue
		}
		if n.lot {
			for _, l := range byLot[n.id] {
				if l.Kind != lotEdge {
					continue
				}
				if !seenLink[l] {
					seenLink[l] = true
					res.Links = append(res.Links, l)
				}
				if _, ok := res.Orders[l.OrderID]; !ok {
					res.Orders[l.OrderID] = n.depth + 1
					queue = append(queue, node{id: l.OrderID, depth: n.depth + 1})
				}
			}
			continue
		}
		for _, l := range byOrder[n.id] {
			if l.Kind != orderEdge {
				continue
			}
			if !seenLink[l] {
				seenLink[l] = true
				res.Links = append(res.Links, l)
			}
			if _, ok := res.Lots[l.LotID]; !ok {
				res.Lots[l.LotID] = n.depth + 1
				queue = append(queue, node{lot: true, id: l.LotID, depth: n.depth + 1})
			}
		}
	}
	sort.Slice(res.Links, func(i, j int) bool {
		a, b := res.Links[i], res.Links[j]
		if a.OrderID != b.OrderID {
			return a.OrderID < b.OrderID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.LotID < b.LotID
	})
	return res
}

// SortedIDs returns a depth map's ids by depth, then id.
func SortedIDs(m map[int64]int) []int64 {
	out := make([]int64, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if m[out[i]] != m[out[j]] {
			return m[out[i]] < m[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}
