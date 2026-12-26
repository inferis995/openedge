package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/redistest"
)

// scopeDB has two areas of one site, each with a gateway and a tag (1 and 2),
// and user 7 limited to the first.
func scopeDB(t *testing.T) *sql.DB {
	t.Helper()
	db := ownSchema(t, "wsscope")
	for _, q := range []string{
		`CREATE TABLE users (id INT PRIMARY KEY, org_id INT)`,
		`CREATE TABLE sites (id INT PRIMARY KEY, org_id INT)`,
		`CREATE TABLE areas (id INT PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id INT PRIMARY KEY, area_id INT)`,
		`CREATE TABLE tags (id INT PRIMARY KEY, gateway_id INT)`,
		`CREATE TABLE user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE user_areas (user_id INT, area_id INT)`,
		`INSERT INTO users VALUES (7, 1), (8, 1)`,
		`INSERT INTO sites VALUES (1, 1)`,
		`INSERT INTO areas VALUES (1, 1), (2, 1)`,
		`INSERT INTO gateways VALUES (1, 1), (2, 2)`,
		`INSERT INTO tags VALUES (1, 1), (2, 2)`,
		`INSERT INTO user_areas VALUES (7, 1)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// opened is a connection of a user to the live values, and what arrives on
// it, "closed" once it has ended.
func opened(t *testing.T, h *RealtimeHandler, db *sql.DB, user int) (*websocket.Conn, <-chan string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/ws/realtime", func(c *gin.Context) {
		c.Set(middleware.UserKey, jwt.MapClaims{"user_id": float64(user), "org_id": 1.0})
		c.Set(middleware.ContextKeyOrganizationID, 1)
	}, plantscope.Guard(db, func(*gin.Context) (int, bool) { return user, true }), h.HandleRealtime)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws/realtime", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	got := make(chan string, 100)
	go func() {
		defer close(got)
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				got <- "closed"
				return
			}
			got <- string(msg)
		}
	}()
	return conn, got
}

func arrived(t *testing.T, got <-chan string) string {
	t.Helper()
	select {
	case m := <-got:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived")
		return ""
	}
}

// Who is limited to some areas gets the values and the alarms of those, live
// too, and a change of the limits reaches the connections already open.
//
//nolint:gocyclo // one scenario, step by step
func TestWebSocketWithinTheUsersOwnAreas(t *testing.T) {
	db := scopeDB(t)
	versions := middleware.TokenVersionLookup
	t.Cleanup(func() { middleware.TokenVersionLookup = versions })
	var version atomic.Int64
	middleware.TokenVersionLookup = func(context.Context, int) (int, error) { return int(version.Load()), nil }

	rdb := redistest.Start(t).Client()
	h := NewRealtimeHandler(rdb, nil)
	h.timings.check = 20 * time.Millisecond
	send := func(msgs ...string) {
		t.Helper()
		for _, m := range msgs {
			if err := rdb.Publish("realtime_updates:1", m); err != nil {
				t.Fatal(err)
			}
		}
	}
	value := func(tag, v int) string { return fmt.Sprintf(`{"tag_id":%d,"org_id":1,"v":%d,"ts":1,"q":0}`, tag, v) }
	values := func(of ...string) string { return `{"kind":"values","values":[` + strings.Join(of, ",") + `]}` }

	for tag := 1; tag <= 2; tag++ {
		if err := rdb.Set(fmt.Sprintf("realtime:%d", tag), value(tag, 5), 0); err != nil {
			t.Fatal(err)
		}
	}
	conn, got := opened(t, h, db, 7)
	// The current values it asks for are its own too.
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"tags":[1,2]}`)); err != nil {
		t.Fatal(err)
	}
	if m := arrived(t, got); !strings.Contains(m, `"tag_id":1,`) || strings.Contains(m, `"tag_id":2,`) {
		t.Fatalf("the current values: %s", m)
	}
	send(`not json`, `{"kind":"alarm","tag_id":2}`, values(value(2, 1), value(1, 1)), `{"kind":"alarm","tag_id":1}`,
		`{"kind":"operation","order":"A"}`)
	for _, want := range []string{values(value(1, 1)), `{"kind":"alarm","tag_id":1}`, `{"kind":"operation","order":"A"}`} {
		if m := arrived(t, got); m != want {
			t.Fatalf("got %s, want %s", m, want)
		}
	}

	// The other area is added: the values of its tag start arriving.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_areas VALUES (7, 2)`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for m := ""; m != values(value(2, 2)); {
		if time.Now().After(deadline) {
			t.Fatal("the new area never arrived")
		}
		send(values(value(2, 2)))
		select {
		case m = <-got:
		case <-time.After(10 * time.Millisecond):
		}
	}

	// An account without limits is given everything, until it gets some: then
	// the connection is opened again.
	conn, all := opened(t, h, db, 8)
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"tags":[2]}`)); err != nil {
		t.Fatal(err)
	}
	if m := arrived(t, all); !strings.Contains(m, `"tag_id":2,`) {
		t.Fatalf("without limits: %s", m)
	}
	time.Sleep(3 * h.timings.check)
	send(values(value(2, 3)))
	if m := arrived(t, all); m != values(value(2, 3)) {
		t.Fatalf("closed for no reason: %s", m)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_sites VALUES (8, 1)`); err != nil {
		t.Fatal(err)
	}
	if m := arrived(t, all); m != "closed" {
		t.Fatalf("a connection opened without limits went on after they were set: %s", m)
	}

	// The password is changed: the connections of the old session end.
	_, old := opened(t, h, db, 8)
	version.Store(1)
	if m := arrived(t, old); m != "closed" {
		t.Fatalf("the connection of a retired session went on: %s", m)
	}
}
