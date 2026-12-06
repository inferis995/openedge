package calc

import (
	"errors"
	"reflect"
	"testing"
)

func TestFindCycle(t *testing.T) {
	// 10 ← 1 (an ordinary tag); 11 ← 10; 12 ← 11: a chain, no cycle.
	deps := map[int][]int{10: {1}, 11: {10}, 12: {11, 1}}
	if c := FindCycle(deps); c != nil {
		t.Fatalf("no cycle: %v", c)
	}
	deps[10] = []int{12}
	c := FindCycle(deps)
	if c == nil {
		t.Fatal("10 → 12 → 11 → 10 is a cycle")
	}
	if c.Path[0] != c.Path[len(c.Path)-1] || len(c.Path) != 4 {
		t.Fatalf("path %v", c.Path)
	}
	if c.Error() == "" {
		t.Fatal("a cycle names itself")
	}
}

func TestCheckDefinition(t *testing.T) {
	existing := map[int][]int{10: {1}, 11: {10}}
	if err := CheckDefinition(existing, 12, []int{11}); err != nil {
		t.Fatal(err)
	}
	var ce *CycleError
	if err := CheckDefinition(existing, 10, []int{11}); !errors.As(err, &ce) {
		t.Fatalf("10 reading 11 which reads 10: %v", err)
	}
	if err := CheckDefinition(existing, 13, []int{13}); !errors.As(err, &ce) {
		t.Fatalf("reading itself: %v", err)
	}
	// Updating a definition replaces its inputs: no longer a cycle.
	if err := CheckDefinition(map[int][]int{10: {11}, 11: {1}}, 11, []int{2}); err != nil {
		t.Fatal(err)
	}
}

func TestTopoOrderAndDownstream(t *testing.T) {
	calcs := map[int][]int{12: {11}, 10: {1}, 11: {10, 2}, 20: {3}}
	rules := map[int][]int{5: {12}, 6: {1}}
	g := BuildGraph(calcs, rules)
	if g.Rank[10] > g.Rank[11] || g.Rank[11] > g.Rank[12] {
		t.Fatalf("order %v", g.Order)
	}
	all := func(int) bool { return true }
	want := []Node{{ID: 10}, {ID: 11}, {ID: 12}, {ID: 5, Rule: true}, {ID: 6, Rule: true}}
	if got := g.Downstream(1, all); !reflect.DeepEqual(got, want) {
		t.Fatalf("downstream of 1: %v", got)
	}
	// A periodic tag is not evaluated by a change of its inputs, nor is what reads it.
	noP := func(id int) bool { return id != 11 }
	if got := g.Downstream(1, noP); !reflect.DeepEqual(got, []Node{{ID: 10}, {ID: 6, Rule: true}}) {
		t.Fatalf("downstream through a periodic tag: %v", got)
	}
	// One component, one worker: 1, 2, 10, 11, 12 and rule 5's inputs together; 3 and 20 apart.
	if g.Group[1] != g.Group[12] || g.Group[2] != g.Group[1] || g.Group[3] == g.Group[1] || g.Group[20] != g.Group[3] {
		t.Fatalf("groups %v", g.Group)
	}
}
