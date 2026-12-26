package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestOnlyTrendViewsAreSaved(t *testing.T) {
	ok := []string{
		"pens=7~c1&range=24h",
		"pens=7~c1,9~c2.h&range=24h&live=1&cmp=7d&y=bar:r&lay=pen&fc=1&show=limits,notes&tab=stats",
		"pens=3~c4&from=2026-10-01T00%3A00%3A00.000Z&to=2026-10-02T00%3A00%3A00.000Z",
	}
	for _, q := range ok {
		if !validTrendViewQuery(q) {
			t.Errorf("refused a trend view: %s", q)
		}
	}
	bad := []string{
		"",
		"range=24h",                             // no pens
		"pens=1&range=24h&script=alert(1)",      // unknown parameter
		"pens=1&pens=2",                         // twice
		"pens=1&y=" + strings.Repeat("a", 4096), // too long
		"%zz",
	}
	for _, q := range bad {
		if validTrendViewQuery(q) {
			t.Errorf("accepted: %.60s", q)
		}
	}
}

func TestATrendViewIsGivenAnotherName(t *testing.T) {
	a := newHistoryAPI(t)
	v := NewTrendViewsHandler(a.DB.DB)
	a.r.GET("/api/trend-views", v.List)
	a.r.DELETE("/api/trend-views/:id", v.Delete)
	a.Exec(`INSERT INTO users (id, username, full_name) VALUES (10, 'anna', ''), (11, 'bruno', 'Bruno B')`)
	const path = "/api/trend-views"
	type body = map[string]any
	list := func(u login) (out []TrendView) {
		t.Helper()
		a.ok(u, http.MethodGet, path, nil, &out)
		return out
	}
	var made struct{ ID int }
	a.ok(anna, http.MethodPost, path, body{"name": "Vasca", "query": "pens=1~c1&range=8h"}, &made)
	id := made.ID
	a.ok(bruno, http.MethodPost, path, body{"name": "Pompe", "query": "pens=3~c1&range=8h"}, nil)
	a.refused(anna, http.MethodPost, path, body{"name": "Vasca", "query": "pens=1~c1&range=1h"}, http.StatusConflict, "name_taken")

	// By an administrator it is still its author's.
	before := list(anna)[1]
	a.ok(boss, http.MethodPost, path, body{"id": id, "name": " Vasca 1 "}, &made)
	after := list(anna)[1]
	if made.ID != id || after.Name != "Vasca 1" || after.Query != before.Query || after.Author != "anna" || *after.CreatedBy != 10 || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("renamed %+v into %+v", before, after)
	}
	a.ok(anna, http.MethodPost, path, body{"id": id, "name": "Vasca 1"}, nil) // its own name
	a.refused(anna, http.MethodPost, path, body{"id": id, "name": "Pompe"}, http.StatusConflict, "name_taken")
	a.refused(bruno, http.MethodPost, path, body{"id": id, "name": "x"}, http.StatusForbidden, "")
	a.refused(rival, http.MethodPost, path, body{"id": id, "name": "x"}, http.StatusNotFound, "")
	a.refused(anna, http.MethodPost, path, body{"id": id, "name": " "}, http.StatusBadRequest, "")
	a.refused(bruno, http.MethodDelete, path+"/"+strconv.Itoa(id), nil, http.StatusForbidden, "")
	if got := list(anna); len(got) != 2 || got[0].Name != "Pompe" || got[0].Author != "Bruno B" || got[1].Name != "Vasca 1" {
		t.Errorf("views: %+v", got)
	}
	if got := list(rival); len(got) != 0 {
		t.Errorf("another organization sees %+v", got)
	}
}
