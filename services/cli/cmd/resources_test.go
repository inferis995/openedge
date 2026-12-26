package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// resourcesCore is a core API with three resources, one booking and one
// service, that keeps the calls it got and their bodies as they came.
type resourcesCore struct {
	lotsCore
	raw string
	srv *httptest.Server
}

const (
	threeResources = `[
	{"id":4,"code":"SALA-1","name":"Sala riunioni","command_tag_id":9,"mode":"auto","state":"on","desired":"on","enabled":true,
	 "window":{"start":"2026-12-07T07:30:00Z","end":"2026-12-07T10:10:00Z","bookings":[12,13]},
	 "next":{"start":"2026-12-07T13:30:00Z","end":"2026-12-07T15:10:00Z","bookings":[14]}},
	{"id":7,"code":"101","name":"Camera 101","command_tag_id":10,"mode":"off","mode_by":"mario","mode_until":"2026-12-07T18:00:00Z",
	 "state":"on","desired":"off","enabled":true},
	{"id":8,"code":"BAIA-2","name":"Baia di carico","command_tag_id":null,"mode":"auto","state":"","desired":"off","enabled":true}]`
	oneBooking = `{"id":12,"external_id":"PMS-77","title":"Riunione","resource":"SALA-1","customer":"Rossi","people":12,"status":"",
	"cancelled":false,"from":"2026-12-07T08:00:00Z","to":"2026-12-07T10:00:00Z","source":"manual"}`
)

func newResourcesCore(t *testing.T) (*resourcesCore, *mcpServer) {
	t.Helper()
	k := &resourcesCore{}
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.calls = append(k.calls, r.Method+" "+r.URL.RequestURI())
		b, _ := io.ReadAll(r.Body)
		k.raw, k.body = string(b), nil
		_ = json.Unmarshal(b, &k.body)
		answers := map[string]string{
			"GET /api/resources":            threeResources,
			"GET /api/resources/bookings":   `[` + oneBooking + `]`,
			"POST /api/resources/bookings":  strings.TrimSuffix(oneBooking, "}") + `,"new":true,"overlaps":[{"id":13,"title":"Colloquio"}]}`,
			"GET /api/resources/services":   `[{"id":2,"code":"POWER","name":"Corrente","rate_per_hour":1.5,"price_kwh":0.3,"run_threshold_kw":0.5}]`,
			"GET /api/resources/connectors": `[{"id":3,"name":"PMS","kind":"csv","enabled":true,"last_status":"ok: 4 new"}]`,
			"GET /api/resources/actions": `[{"id":1,"resource":"SALA-1","action":"on","reason":"manual:mario","ok":false,"detail":"no broker",
				"attempts":3,"at":"2026-12-07T07:30:00Z"}]`,
		}
		if a, ok := answers[r.Method+" "+r.URL.Path]; ok {
			_, _ = io.WriteString(w, a)
			return
		}
		_, _ = io.WriteString(w, `{"answer":"`+r.URL.Path+`"}`)
	}))
	t.Cleanup(k.srv.Close)
	return k, &mcpServer{client: api.New(k.srv.URL, "token", 2)}
}

// cli runs "openedge resources args…" against the core and answers what it
// printed.
func (k *resourcesCore) cli(t *testing.T, args ...string) (string, error) {
	t.Helper()
	was, wasURL := os.Stdout, flagURL
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	flagURL, flagJSON, os.Stdout = k.srv.URL, false, out
	defer func() { flagURL, os.Stdout = wasURL, was }()
	c := bookedResourcesCommand()
	c.SilenceErrors, c.SilenceUsage = true, true
	c.SetArgs(args)
	cerr := c.Execute()
	_ = out.Close()
	b, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b), cerr
}

func file(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Every command asks for the right thing with the right body, and prints
// what came back.
func TestResourcesCommands(t *testing.T) {
	k, _ := newResourcesCore(t)
	room := file(t, "sala.json", `{"code":"SALA-9","command_tag_id":9}`)
	sheet := file(t, "prenotazioni.csv", "id;sala\n1;SALA-1\n")
	for _, c := range []struct {
		args  []string
		call  string
		body  map[string]interface{}
		print string
	}{
		{[]string{"plan", "sala-1", "--from", "2026-12-07"}, "GET /api/resources/4/plan?from=2026-12-07", nil, "/api/resources/4/plan"},
		{[]string{"plan", "101"}, "GET /api/resources/7/plan", nil, "/api/resources/7/plan"},
		{[]string{"plan", "101", "--id"}, "GET /api/resources/101/plan", nil, "/api/resources/101/plan"},
		{[]string{"mode", "SALA-1", "off", "--until", "2026-12-07T18:00:00Z"}, "PUT /api/resources/4/mode",
			map[string]interface{}{"mode": "off", "until": "2026-12-07T18:00:00Z"}, "/api/resources/4/mode"},
		{[]string{"mode", "4", "auto", "--id"}, "PUT /api/resources/4/mode", map[string]interface{}{"mode": "auto"}, "/api/resources/4/mode"},
		{[]string{"save", "-f", room}, "POST /api/resources", map[string]interface{}{"code": "SALA-9", "command_tag_id": 9.0}, "/api/resources"},
		{[]string{"save", "-f", room, "--id", "4"}, "PUT /api/resources/4",
			map[string]interface{}{"code": "SALA-9", "command_tag_id": 9.0}, "/api/resources/4"},
		{[]string{"actions", "--to", "2026-12-08"}, "GET /api/resources/actions?to=2026-12-08", nil, "no broker"},
		{[]string{"actions", "101"}, "GET /api/resources/actions?resource_id=7", nil, "manual:mario"},
		{[]string{"charges", "--from", "2026-11-01", "--to", "2026-12-01"}, "GET /api/resources/charges?from=2026-11-01&to=2026-12-01", nil,
			"/api/resources/charges"},
		{[]string{"savings"}, "GET /api/resources/savings", nil, "/api/resources/savings"},
		{[]string{"kpis", "--from", "2026-11-01"}, "GET /api/resources/kpis?from=2026-11-01", nil, "/api/resources/kpis"},

		{[]string{"bookings", "list", "--resource", "101", "--customer", "Rossi & figli", "--from", "2026-12-07", "--to", "2026-12-08"},
			"GET /api/resources/bookings?customer=Rossi+%26+figli&from=2026-12-07&resource=101&to=2026-12-08", nil, "PMS-77"},
		{[]string{"bookings", "save", "--resource", "SALA-1", "--title", "Riunione", "--start", "2026-12-07 09:00", "--people", "12"},
			"POST /api/resources/bookings", map[string]interface{}{"resource": "SALA-1", "title": "Riunione", "start": "2026-12-07 09:00", "people": 12.0},
			"Colloquio"},
		// One already there, by its name in the other system or by its id:
		// the fields given change, the cleared ones are emptied.
		{[]string{"bookings", "save", "--external-id", "PMS-77", "--estimated-start", "2026-12-07T09:30:00+01:00", "--clear", "customer", "--clear", "people"},
			"POST /api/resources/bookings", map[string]interface{}{"external_id": "PMS-77", "estimated_start": "2026-12-07T09:30:00+01:00",
				"customer": nil, "people": nil}, `"new": true`},
		{[]string{"bookings", "save", "--id", "12", "--cancelled=false", "--clear", "actual_end"}, "PUT /api/resources/bookings/12",
			map[string]interface{}{"cancelled": false, "actual_end": nil}, "/api/resources/bookings/12"},
		{[]string{"bookings", "cancel", "12"}, "PUT /api/resources/bookings/12", map[string]interface{}{"cancelled": true}, "/api/resources/bookings/12"},
		{[]string{"bookings", "delete", "12"}, "DELETE /api/resources/bookings/12", nil, "Booking 12 deleted"},

		{[]string{"services", "list"}, "GET /api/resources/services", nil, "Corrente"},
		{[]string{"services", "save", "--code", "AIR", "--rate", "2"}, "POST /api/resources/services",
			map[string]interface{}{"code": "AIR", "rate_per_hour": 2.0}, "/api/resources/services"},
		// The fields not given stay; no price is the organization's.
		{[]string{"services", "save", "--id", "2", "--rate", "3"}, "PUT /api/resources/services/2",
			map[string]interface{}{"code": "POWER", "name": "Corrente", "rate_per_hour": 3.0, "price_kwh": 0.3, "run_threshold_kw": 0.5}, "/api/resources/services/2"},
		{[]string{"services", "save", "--id", "2", "--price", ""}, "PUT /api/resources/services/2",
			map[string]interface{}{"code": "POWER", "name": "Corrente", "rate_per_hour": 1.5, "price_kwh": nil, "run_threshold_kw": 0.5}, "/api/resources/services/2"},
		{[]string{"services", "save", "--id", "2", "--run-threshold", "0"}, "PUT /api/resources/services/2",
			map[string]interface{}{"code": "POWER", "name": "Corrente", "rate_per_hour": 1.5, "price_kwh": 0.3, "run_threshold_kw": 0.0}, "/api/resources/services/2"},
		{[]string{"services", "delete", "2"}, "DELETE /api/resources/services/2", nil, "Service 2 deleted"},

		{[]string{"connectors", "list"}, "GET /api/resources/connectors", nil, "ok: 4 new"},
		{[]string{"connectors", "run", "3"}, "POST /api/resources/connectors/3/run", map[string]interface{}{}, "/api/resources/connectors/3/run"},
		{[]string{"connectors", "import", "3", sheet}, "POST /api/resources/connectors/3/import", nil, "/api/resources/connectors/3/import"},
	} {
		out, err := k.cli(t, c.args...)
		if err != nil {
			t.Errorf("%v: %v", c.args, err)
			continue
		}
		if k.last() != c.call || !reflect.DeepEqual(k.body, c.body) {
			t.Errorf("%v: %s %v, want %s %v", c.args, k.last(), k.body, c.call, c.body)
		}
		if !strings.Contains(out, c.print) {
			t.Errorf("%v printed %q, want %q in it", c.args, out, c.print)
		}
	}
	if k.raw != "id;sala\n1;SALA-1\n" {
		t.Errorf("the file imported as %q", k.raw)
	}
}

// What a command cannot do is said before anything is sent.
func TestResourcesCommandsRefused(t *testing.T) {
	k, _ := newResourcesCore(t)
	for _, args := range [][]string{
		{"plan", "7"},                      // an id, not a code
		{"plan", "SALA-1", "--id"},         // a code, not an id
		{"mode", "NESSUNA", "on"},          // no such resource
		{"bookings", "save"},               // nothing given
		{"bookings", "save", "--id", "12"}, // nothing to change
		{"bookings", "save", "--id", "12", "--external-id", "PMS-77", "--title", "x"},
		{"bookings", "save", "--id", "12", "--title", "x", "--clear", "title"},
		{"services", "save", "--rate", "2"}, // a new one without its code
		{"services", "save", "--id", "9", "--rate", "2"},
		{"save"},
		{"connectors", "import", "3", "/nowhere.csv"},
	} {
		k.calls = nil
		if _, err := k.cli(t, args...); err == nil {
			t.Errorf("%v accepted", args)
		}
		for _, call := range k.calls {
			if !strings.HasPrefix(call, "GET ") {
				t.Errorf("%v sent %s", args, call)
			}
		}
	}
}

// The list says where each resource is, where it should be, why and what
// comes next.
func TestResourcesListSaysWhy(t *testing.T) {
	k, _ := newResourcesCore(t)
	out, err := k.cli(t, "list")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var cells []string
		for _, c := range strings.Split(line, "  ") {
			if c = strings.TrimSpace(c); c != "" {
				cells = append(cells, c)
			}
		}
		rows = append(rows, cells)
	}
	want := [][]string{
		{ColorBold + "ID", "CODE", "NAME", "STATE", "SHOULD BE", "WHY", "NEXT" + ColorReset},
		{"4", "SALA-1", "Sala riunioni", "on", "on", "booking 12, 13 until 2026-12-07T10:10:00Z", "2026-12-07T13:30:00Z → 2026-12-07T15:10:00Z"},
		{"7", "101", "Camera 101", "on", "off", "by hand (mario) until 2026-12-07T18:00:00Z", "-"},
		{"8", "BAIA-2", "Baia di carico", "-", "off", "no booking, not commanded", "-"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("printed\n%s", out)
	}
}

// An override may be given as how long it lasts.
func TestResourceModeForAWhile(t *testing.T) {
	k, _ := newResourcesCore(t)
	if _, err := k.cli(t, "mode", "SALA-1", "on", "--until", "2h"); err != nil {
		t.Fatal(err)
	}
	until, err := time.Parse(time.RFC3339, k.body["until"].(string))
	if left := time.Until(until); err != nil || left < 119*time.Minute || left > 121*time.Minute {
		t.Errorf("until %v (%v)", k.body["until"], err)
	}
}

// A refusal is said once, by Execute: neither cobra's own line nor the usage.
func TestResourcesRefusalIsSaidOnce(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"module 'resources' is disabled for this organization","code":"module_disabled","module":"resources"}`)
	}))
	defer core.Close()
	var said bytes.Buffer
	rootCmd.SetOut(&said)
	rootCmd.SetErr(&said)
	defer func() { rootCmd.SetOut(nil); rootCmd.SetErr(nil) }()
	for _, args := range [][]string{{"resources", "list"}, {"resources", "bookings", "list"}} {
		rootCmd.SetArgs(append(args, "--url", core.URL))
		if err := rootCmd.Execute(); err == nil || !strings.Contains(err.Error(), `module "resources" is switched off`) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if said.Len() > 0 {
		t.Errorf("said twice: %s", said.String())
	}
}

// The tools ask for the same things: a resource by its code, a booking by its
// name or its id, null for a field to empty.
func TestResourcesTools(t *testing.T) {
	k, s := newResourcesCore(t)
	for _, c := range []struct {
		tool string
		args map[string]interface{}
		call string // "": refused
		body map[string]interface{}
	}{
		{"list_bookings", map[string]interface{}{"resource": float64(1234567), "from": "2026-12-07"}, "GET /api/resources/bookings?from=2026-12-07&resource=1234567", nil},
		{"list_bookings", map[string]interface{}{"customer": "Rossi"}, "GET /api/resources/bookings?customer=Rossi", nil},
		{"save_booking", map[string]interface{}{"resource": "SALA-1", "start": "2026-12-07T09:00:00+01:00", "people": float64(12)},
			"POST /api/resources/bookings", map[string]interface{}{"resource": "SALA-1", "start": "2026-12-07T09:00:00+01:00", "people": 12.0}},
		{"save_booking", map[string]interface{}{"external_id": "PMS-77", "customer": nil, "end": "2026-12-07T12:00:00+01:00"},
			"POST /api/resources/bookings", map[string]interface{}{"external_id": "PMS-77", "customer": nil, "end": "2026-12-07T12:00:00+01:00"}},
		{"save_booking", map[string]interface{}{"booking_id": float64(12), "cancelled": true}, "PUT /api/resources/bookings/12",
			map[string]interface{}{"cancelled": true}},
		{"save_booking", map[string]interface{}{"booking_id": float64(12)}, "", nil},
		{"save_booking", map[string]interface{}{"booking_id": "PMS-77", "start": "2026-12-07T09:00:00+01:00"}, "", nil},
		{"list_resources", map[string]interface{}{}, "GET /api/resources", nil},
		{"list_resources", map[string]interface{}{"resource": nil, "from": nil}, "GET /api/resources", nil},
		{"list_resources", map[string]interface{}{"resource": "sala-1", "to": "2026-12-09"}, "GET /api/resources/4/plan?to=2026-12-09", nil},
		{"list_resources", map[string]interface{}{"resource": float64(101)}, "GET /api/resources/7/plan", nil},
		{"list_resources", map[string]interface{}{"resource_id": float64(101)}, "GET /api/resources/101/plan", nil},
		{"list_resources", map[string]interface{}{"resource": "7"}, "", nil},
		{"set_resource_mode", map[string]interface{}{"resource": "SALA-1", "mode": "on", "until": "2026-12-07T18:00:00Z"}, "PUT /api/resources/4/mode",
			map[string]interface{}{"mode": "on", "until": "2026-12-07T18:00:00Z"}},
		{"set_resource_mode", map[string]interface{}{"resource_id": float64(7), "mode": "auto"}, "PUT /api/resources/7/mode", map[string]interface{}{"mode": "auto"}},
		{"set_resource_mode", map[string]interface{}{"mode": "on"}, "", nil},
		{"get_resource_charges", map[string]interface{}{"from": "2026-11-01", "to": "2026-12-01"}, "GET /api/resources/charges?from=2026-11-01&to=2026-12-01", nil},
		{"get_resource_savings", map[string]interface{}{}, "GET /api/resources/savings", nil},
		{"get_resource_kpis", map[string]interface{}{}, "GET /api/resources/kpis", nil},
	} {
		k.calls, k.body = []string{""}, nil
		out, err := s.executeTool(c.tool, c.args)
		if c.call == "" {
			if err == nil || !strings.HasPrefix(k.last()+"GET", "GET") {
				t.Errorf("%s %v accepted: %s", c.tool, c.args, k.last())
			}
			continue
		}
		if err != nil {
			t.Errorf("%s %v: %v", c.tool, c.args, err)
			continue
		}
		k.want(t, c.call, c.body)
		if c.tool == "save_booking" && k.last()[:4] == "POST" && !strings.Contains(out, "overlaps") {
			t.Errorf("the overlaps are not told: %s", out)
		}
	}
	for _, name := range []string{"list_bookings", "list_resources", "get_resource_charges", "get_resource_savings", "get_resource_kpis"} {
		if tool, ok := classicTool(name); !ok || !isReadOnlyTool(tool) {
			t.Errorf("%s is a read-only tool", name)
		}
	}
	for _, name := range []string{"save_booking", "set_resource_mode"} {
		if tool, ok := classicTool(name); !ok || isReadOnlyTool(tool) {
			t.Errorf("%s changes something", name)
		}
	}
	// What acts on the plant at once is told as a write to it, whatever its verb.
	for _, name := range []string{"set_resource_mode", "activate_scene", "override_schedule", "set_bacnet_schedule", "confirm_batch_phase"} {
		if tool, ok := classicTool(name); !ok || !isDestructiveTool(tool) {
			t.Errorf("%s writes to the plant", name)
		}
	}
	// Code mode, the default, tells that a field may be null.
	if out, err := s.codeSearch(map[string]interface{}{"query": "save booking", "limit": float64(1)}); err != nil ||
		!strings.Contains(out, `"customer":"string or null: `) {
		t.Errorf("search: %s (%v)", out, err)
	}
}
