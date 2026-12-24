package main

import (
	"context"
	"database/sql"
	"fmt"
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
	if _, err = admin.ExecContext(t.Context(), `CREATE DATABASE ` + name); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.ExecContext(context.Background(), `DROP DATABASE `+name+` WITH (FORCE)`) }()
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	// An empty database: nothing this release needs is in it.
	conn, err := db.Connect(db.Config{Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pass, Database: name})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	router := gin.New()
	router.Use(schemaGate())
	router.GET("/ready", handlers.NewHealthHandler(conn, nil).Ready)
	router.POST("/api/tags", func(c *gin.Context) { c.Status(http.StatusCreated) })
	router.GET("/api/tags", func(c *gin.Context) { c.Status(http.StatusOK) })
	if code, body := get(router, "GET", "/ready"); code != 503 || !strings.Contains(body, "schema: ") {
		t.Errorf("/ready %d %s", code, body)
	}
	if code, body := get(router, "POST", "/api/tags"); code != 503 || !strings.Contains(body, "schema_incomplete") {
		t.Errorf("a change was accepted: %d %s", code, body)
	}
	if code, _ := get(router, "GET", "/api/tags"); code != 200 {
		t.Errorf("reading was refused: %d", code)
	}
	if refuseIncomplete("mqtt") == nil || refuseIncomplete("rule") != nil {
		t.Error("the commands from outside are the ones to refuse")
	}
}
