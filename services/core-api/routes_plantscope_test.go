package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// Every API route says what an account limited to some sites or areas gets
// from it (internal/plantscope, Routes). A route left out is refused to those
// accounts, which is safe and looks like a fault: whoever adds one decides.
func TestEveryRouteHasAPlantScope(t *testing.T) {
	used := map[*plantscope.Route]map[string]bool{} // the parameters found in the paths of each rule
	for _, r := range parseRoutes(t) {
		if !strings.HasPrefix(r.path, "/api/") {
			continue
		}
		methods := []string{r.method}
		if r.method == "Any" {
			methods = []string{"GET", "POST"}
		}
		for _, m := range methods {
			rule, ok := plantscope.Rule(m, r.path)
			if !ok {
				t.Errorf("%s %s (%s) has no rule for the accounts limited to some sites or areas: add it to Routes in internal/plantscope/routes.go", m, r.path, r.pos)
				continue
			}
			if used[rule] == nil {
				used[rule] = map[string]bool{}
			}
			for p := range rule.Params {
				if slices.Contains(strings.Split(r.path, "/"), ":"+p) {
					used[rule][p] = true
				}
			}
		}
	}
	for i := range plantscope.Routes {
		r := &plantscope.Routes[i]
		if used[r] == nil {
			t.Errorf("the rule %s %s covers no route", r.Method, r.Path)
			continue
		}
		for p := range r.Params {
			if !used[r][p] {
				t.Errorf("the rule %s %s reads the parameter %q, which none of its routes has", r.Method, r.Path, p)
			}
		}
	}
}
