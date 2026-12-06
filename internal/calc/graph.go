package calc

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// The dependency graph: a calculated tag depends on the tags its expression
// names, which may be calculated tags themselves. A cycle has no value, so it
// is refused when a definition is saved; the rest is evaluated in topological
// order, so a chain settles in one pass.

// CycleError names the tags of a cycle, in order (the first repeated at the end).
type CycleError struct{ Path []int }

func (e *CycleError) Error() string {
	parts := make([]string, len(e.Path))
	for i, id := range e.Path {
		parts[i] = "t" + strconv.Itoa(id)
	}
	return "dependency cycle: " + strings.Join(parts, " → ")
}

// FindCycle answers a cycle among the calculated tags, nil when there is none.
// deps maps a calculated tag to the tags it reads; a tag that is not a key is
// an ordinary (read) tag.
func FindCycle(deps map[int][]int) *CycleError {
	const (
		white = iota
		grey
		black
	)
	color := make(map[int]int, len(deps))
	var stack []int
	var found *CycleError
	var visit func(int) bool
	visit = func(n int) bool {
		color[n] = grey
		stack = append(stack, n)
		for _, d := range deps[n] {
			if _, calc := deps[d]; !calc {
				continue
			}
			switch color[d] {
			case grey:
				// The cycle is the stack from d's first appearance.
				i := len(stack) - 1
				for i >= 0 && stack[i] != d {
					i--
				}
				path := append(append([]int(nil), stack[i:]...), d)
				found = &CycleError{Path: path}
				return true
			case white:
				if visit(d) {
					return true
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[n] = black
		return false
	}
	for _, n := range sortedKeys(deps) {
		if color[n] == white && visit(n) {
			return found
		}
	}
	return nil
}

// TopoOrder orders the calculated tags so that each comes after every
// calculated tag it reads. deps must have no cycle.
func TopoOrder(deps map[int][]int) []int {
	indeg := make(map[int]int, len(deps))
	users := map[int][]int{}
	for n, ds := range deps {
		if _, ok := indeg[n]; !ok {
			indeg[n] = 0
		}
		seen := map[int]bool{}
		for _, d := range ds {
			if _, calc := deps[d]; !calc || seen[d] {
				continue
			}
			seen[d] = true
			indeg[n]++
			users[d] = append(users[d], n)
		}
	}
	var ready []int
	for n, k := range indeg {
		if k == 0 {
			ready = append(ready, n)
		}
	}
	sort.Ints(ready)
	out := make([]int, 0, len(deps))
	for len(ready) > 0 {
		n := ready[0]
		ready = ready[1:]
		out = append(out, n)
		us := users[n]
		sort.Ints(us)
		for _, u := range us {
			indeg[u]--
			if indeg[u] == 0 {
				ready = append(ready, u)
			}
		}
	}
	return out
}

// CheckDefinition says whether a definition can be saved: the organization's
// calculated tags (id → inputs) with this one put in (or replaced) must have
// no cycle.
func CheckDefinition(existing map[int][]int, tagID int, inputs []int) error {
	deps := make(map[int][]int, len(existing)+1)
	for k, v := range existing {
		deps[k] = v
	}
	deps[tagID] = inputs
	for _, in := range inputs {
		if in == tagID {
			return &CycleError{Path: []int{tagID, tagID}}
		}
	}
	if c := FindCycle(deps); c != nil {
		return c
	}
	return nil
}

func sortedKeys(m map[int][]int) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// unionFind groups tags that must be evaluated on the same worker: a
// calculated tag with its inputs, transitively.
type unionFind struct{ parent map[int]int }

func newUnionFind() *unionFind { return &unionFind{parent: map[int]int{}} }

func (u *unionFind) find(x int) int {
	p, ok := u.parent[x]
	if !ok {
		u.parent[x] = x
		return x
	}
	if p == x {
		return x
	}
	r := u.find(p)
	u.parent[x] = r
	return r
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	// The smaller id is the root: the same grouping always gets the same
	// worker, whatever order the definitions came in.
	if rb < ra {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
}

// Graph is the evaluation plan of a set of definitions.
type Graph struct {
	// Order is the calculated tags in topological order.
	Order []int
	// Rank is each calculated tag's position in Order.
	Rank map[int]int
	// Readers is, for each tag, the calculated tags and rules reading it
	// directly.
	Readers map[int][]Node
	// Group is, for each tag (input or calculated), the smallest tag id of
	// its connected component: one component, one worker.
	Group map[int]int
}

// Node is one thing evaluated: a calculated tag (Rule false, ID its tag id)
// or a rule (Rule true, ID the rule's id).
type Node struct {
	ID   int
	Rule bool
}

func (n Node) String() string {
	if n.Rule {
		return fmt.Sprintf("rule %d", n.ID)
	}
	return fmt.Sprintf("t%d", n.ID)
}

// BuildGraph plans calculated tags (id → inputs) and rules (id → inputs).
// The calculated tags must have no cycle (FindCycle first).
func BuildGraph(calcs map[int][]int, rules map[int][]int) *Graph {
	g := &Graph{Order: TopoOrder(calcs), Rank: map[int]int{}, Readers: map[int][]Node{}, Group: map[int]int{}}
	for i, id := range g.Order {
		g.Rank[id] = i
	}
	uf := newUnionFind()
	for _, id := range sortedKeys(calcs) {
		uf.find(id)
		for _, in := range calcs[id] {
			uf.union(id, in)
			g.Readers[in] = append(g.Readers[in], Node{ID: id})
		}
	}
	for _, id := range sortedKeys(rules) {
		ins := rules[id]
		for i, in := range ins {
			uf.find(in)
			if i > 0 {
				uf.union(ins[0], in)
			}
			g.Readers[in] = append(g.Readers[in], Node{ID: id, Rule: true})
		}
	}
	for x := range uf.parent {
		g.Group[x] = uf.find(x)
	}
	return g
}

// RuleGroup is the component of a rule (the group of its first input).
func (g *Graph) RuleGroup(inputs []int) (int, bool) {
	if len(inputs) == 0 {
		return 0, false
	}
	grp, ok := g.Group[inputs[0]]
	return grp, ok
}

// Downstream is what has to be evaluated, in order, after tag changed:
// the calculated tags reading it (transitively) and the rules reading any of
// them. follow says whether a calculated tag is evaluated on a change of its
// inputs (on_change) — a periodic one is not, and neither is what reads it,
// from this change.
func (g *Graph) Downstream(tag int, follow func(calcTag int) bool) []Node {
	seenCalc := map[int]bool{}
	seenRule := map[int]bool{}
	var calcs []int
	var rules []int
	queue := []int{tag}
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		for _, r := range g.Readers[t] {
			if r.Rule {
				if !seenRule[r.ID] {
					seenRule[r.ID] = true
					rules = append(rules, r.ID)
				}
				continue
			}
			if seenCalc[r.ID] || !follow(r.ID) {
				continue
			}
			seenCalc[r.ID] = true
			calcs = append(calcs, r.ID)
			queue = append(queue, r.ID)
		}
	}
	sort.Slice(calcs, func(i, j int) bool { return g.Rank[calcs[i]] < g.Rank[calcs[j]] })
	sort.Ints(rules)
	out := make([]Node, 0, len(calcs)+len(rules))
	for _, c := range calcs {
		out = append(out, Node{ID: c})
	}
	for _, r := range rules {
		out = append(out, Node{ID: r, Rule: true})
	}
	return out
}
