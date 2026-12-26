package mesroles

import "testing"

func TestWhoMayDoWhat(t *testing.T) {
	press, paint := []int{1}, []int{2}
	manager := Access{Manager: Scope{Areas: []int{1}}}
	planner := Access{Planner: Scope{Areas: []int{1}}}
	viewer := Access{ReadOnly: Scope{All: true}}
	both := Access{ReadOnly: Scope{All: true}, Manager: Scope{Areas: []int{1}}}
	for _, x := range []struct {
		name  string
		a     Access
		l     Level
		areas []int
		want  bool
	}{
		{"an operator operates", Access{}, Operate, press, true},
		{"an operator does not plan", Access{}, Plan, press, false},
		{"a manager in their area", manager, Manage, press, true},
		{"a manager plans too", manager, Plan, press, true},
		{"a manager elsewhere", manager, Manage, paint, false},
		{"an order nowhere is the whole organization's", manager, Plan, nil, false},
		{"an order across two areas", manager, Manage, []int{2, 1}, true},
		{"a planner plans", planner, Plan, press, true},
		{"a planner does not manage", planner, Manage, press, false},
		{"a viewer touches nothing", viewer, Operate, press, false},
		{"a viewer, not even what has no area", viewer, Operate, nil, false},
		{"a viewer who manages one area", both, Operate, press, true},
		{"and only that one", both, Operate, paint, false},
	} {
		if got := x.a.May(x.l, x.areas); got != x.want {
			t.Errorf("%s: %v", x.name, got)
		}
	}
}
