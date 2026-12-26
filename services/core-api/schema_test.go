package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
)

func get(h http.Handler, method, path string) (int, string) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, path, nil))
	return w.Code, w.Body.String()
}

// Alive and not ready from the first moment; the router when there is one.
func TestFrontDoor(t *testing.T) {
	f := &frontDoor{}
	if code, body := get(f, "GET", "/health"); code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("/health %d %s", code, body)
	}
	for _, path := range []string{"/ready", "/api/tags", "/health/ha"} {
		if code, body := get(f, "GET", path); code != 503 || !strings.Contains(body, "starting") {
			t.Errorf("%s %d %s", path, code, body)
		}
	}
	router := gin.New()
	router.GET("/ready", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	f.srv = &http.Server{}
	f.open(router)
	if code, _ := get(f, "GET", "/ready"); code != 204 {
		t.Errorf("after the start: %d", code)
	}
}

func TestAllowedIncomplete(t *testing.T) {
	for request, want := range map[string]bool{
		"GET /api/tags":                             true,
		"POST /api/auth/login":                      true,
		"POST /api/alarms/7/ack":                    true,
		"POST /api/alarms/ack":                      true,
		"POST /api/i3x/v1/alarms/7/acknowledge":     true,
		"POST /api/history/batch":                   true,
		"POST /api/edge/heartbeat":                  true,
		"POST /api/system/restore":                  true,
		"POST /api/tags":                            false,
		"PUT /api/system/settings":                  false,
		"DELETE /api/users/3":                       false,
		"POST /api/tags/3/write":                    false,
		"PUT /api/i3x/v1/properties/3/value":        false,
		"POST /api/alarms/7/shelve":                 false,
		"POST /api/organizations/1/acknowledged-by": false,
	} {
		method, path, _ := strings.Cut(request, " ")
		if got := allowedIncomplete(method, path); got != want {
			t.Errorf("%s: %v", request, got)
		}
	}
}

// The plant's own logic goes on during an incomplete upgrade: what stops it goes
// through, what starts it does not.
func TestStopsThePlant(t *testing.T) {
	for _, c := range []struct {
		request, body string
		want          bool
	}{
		{"POST /api/sequences/5/abort", "", true},
		{"POST /api/sequence-runs/9/commands", `{"command":"hold"}`, true},
		{"POST /api/sequence-runs/9/commands", `{"command":"abort"}`, true},
		{"POST /api/sequence-runs/9/commands", `{"command":"resume"}`, false},
		{"POST /api/sequence-runs/9/commands", `{"command":"confirm"}`, false},
		{"POST /api/batches/3/commands", `{"command":"hold","reason":"leak"}`, true},
		{"POST /api/batches/3/commands", `{"command":"pause"}`, true},
		{"POST /api/batches/3/commands", `{"command":"stop"}`, true},
		{"POST /api/batches/3/commands", `{"command":"abort"}`, true},
		{"POST /api/batches/3/commands", `{"command":"start"}`, false},
		{"POST /api/batches/3/commands", `{"command":"restart"}`, false},
		// What the handler would understand is what counts.
		{"POST /api/batches/3/commands", `{"command":"stop","Command":"start"}`, false},
		{"POST /api/batches/3/commands", `{"reason":"stop"}`, false},
		{"POST /api/batches/3/commands", `stop`, false},
		{"POST /api/batches/3/commands", "", false},
		{"POST /api/tags/7/release", "", true},
		{"DELETE /api/interlocks/2/bypass", "", true},
		{"DELETE /api/automation/schedules/4/override", "", true},
		{"POST /api/automation/scenes/4/deactivate", "", true},
		{"PUT /api/resources/6/mode", `{"mode":"off"}`, true},
		{"PUT /api/resources/6/mode", `{"mode":"auto"}`, true},
		{"PUT /api/resources/6/mode", `{"mode":"on"}`, false},

		{"POST /api/sequences/5/start", "", false},
		{"POST /api/interlocks/2/bypass", "", false},
		{"POST /api/interlocks/2/reset", "", false},
		{"POST /api/automation/schedules/4/override", "", false},
		{"POST /api/automation/scenes/4/activate", "", false},
		{"POST /api/tags/7/write", "", false},
		// Of a document, not of the plant.
		{"POST /api/batches/3/release", "", false},
		{"POST /api/compliance/retention/holds/3/release", "", false},
	} {
		method, path, _ := strings.Cut(c.request, " ")
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(c.body))
		if got := stopsThePlant(r); got != c.want {
			t.Errorf("%s %s: %v", c.request, c.body, got)
		}
		if left, err := io.ReadAll(r.Body); err != nil || string(left) != c.body {
			t.Errorf("%s: the handler gets %q (%v)", c.request, left, err)
		}
	}
}

// A release that did not get its schema says so, and accepts no change.
func TestIncompleteSchema(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	name := fmt.Sprintf("ready_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.ExecContext(context.Background(), `DROP DATABASE `+name+` WITH (FORCE)`) }()
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	// An empty database: nothing this release needs is in it.
	cfg := db.Config{Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pass, Database: name}
	conn, err := db.Connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	router := gin.New()
	router.Use(schemaGate())
	router.GET("/ready", handlers.NewHealthHandler(conn, nil).Ready)
	router.POST("/api/tags", func(c *gin.Context) { c.Status(http.StatusCreated) })
	router.GET("/api/tags", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST("/api/sequences/:id/abort", func(c *gin.Context) { c.Status(http.StatusOK) })
	if code, body := get(router, "GET", "/ready"); code != 503 || !strings.Contains(body, "schema: ") {
		t.Errorf("/ready %d %s", code, body)
	}
	if code, body := get(router, "POST", "/api/tags"); code != 503 || !strings.Contains(body, "schema_incomplete") {
		t.Errorf("a change was accepted: %d %s", code, body)
	}
	if code, _ := get(router, "GET", "/api/tags"); code != 200 {
		t.Errorf("reading was refused: %d", code)
	}
	if code, body := get(router, "POST", "/api/sequences/5/abort"); code != 200 {
		t.Errorf("an operator cannot abort a sequence: %d %s", code, body)
	}
	if refuseIncomplete("mqtt") == nil || refuseIncomplete("rule") != nil {
		t.Error("the commands from outside are the ones to refuse")
	}

	// With the schema complete they are accepted, here as for the tests after.
	if err = dbtest.Open(t).QueryRowContext(t.Context(), `SELECT current_database()`).Scan(&cfg.Database); err != nil {
		t.Fatal(err)
	}
	whole, err := db.Connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = whole.Close() }()
	if code, body := get(router, "POST", "/api/tags"); code != 201 || refuseIncomplete("mqtt") != nil {
		t.Errorf("a change is still refused: %d %s", code, body)
	}
}
