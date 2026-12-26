package handlers

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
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

// feedOf is the feed as guardFeed gives it to a user, and whether the
// connection was ended.
func feedOf(t *testing.T, db *sql.DB, user int, in <-chan *redis.Message) (<-chan *redis.Message, context.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	var out <-chan *redis.Message
	r := gin.New()
	r.GET("/api/ws/realtime", func(c *gin.Context) {
		c.Set(middleware.UserKey, jwt.MapClaims{"user_id": float64(user)})
	}, plantscope.Guard(db, func(*gin.Context) (int, bool) { return user, true }), func(c *gin.Context) {
		var err error
		if out, err = guardFeed(ctx, cancel, c, in); err != nil {
			t.Error(err)
		}
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/ws/realtime", nil))
	if out == nil {
		t.Fatalf("no feed: %d %s", w.Code, w.Body)
	}
	return out, ctx
}

func next(t *testing.T, feed <-chan *redis.Message) string {
	t.Helper()
	select {
	case m := <-feed:
		return m.Payload
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived")
		return ""
	}
}

// Who is limited to some areas gets the values and the alarms of those, live
// too, and a change of the limits reaches the connections already open.
func TestWebSocketWithinTheUsersOwnAreas(t *testing.T) {
	db := scopeDB(t)
	was := wsRecheckEvery
	wsRecheckEvery = 20 * time.Millisecond
	t.Cleanup(func() { wsRecheckEvery = was })
	versions := middleware.TokenVersionLookup
	t.Cleanup(func() { middleware.TokenVersionLookup = versions })
	var version atomic.Int64
	middleware.TokenVersionLookup = func(context.Context, int) (int, error) { return int(version.Load()), nil }

	in := make(chan *redis.Message, 10)
	send := func() {
		for _, m := range []string{
			`{"tag_id":2,"org_id":1,"v":1}`, `not json`, `{"kind":"alarm","tag_id":2}`,
			`{"tag_id":1,"org_id":1,"v":1}`, `{"kind":"alarm","tag_id":1}`, `{"kind":"operation","order":"A"}`,
		} {
			in <- &redis.Message{Payload: m}
		}
	}
	feed, _ := feedOf(t, db, 7, in)
	send()
	for _, want := range []string{`{"tag_id":1,"org_id":1,"v":1}`, `{"kind":"alarm","tag_id":1}`, `{"kind":"operation","order":"A"}`} {
		if got := next(t, feed); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}

	// The other area is added: the values of its tag start arriving.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_areas VALUES (7, 2)`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for got := ""; got != `{"tag_id":2,"org_id":1,"v":2}`; {
		if time.Now().After(deadline) {
			t.Fatal("the new area never arrived")
		}
		select {
		case in <- &redis.Message{Payload: `{"tag_id":2,"org_id":1,"v":2}`}:
		case m := <-feed:
			got = m.Payload
		case <-time.After(10 * time.Millisecond):
		}
	}

	// An account without limits is given everything, until it gets some: then
	// the connection is opened again.
	all := make(chan *redis.Message, 10)
	free, open := feedOf(t, db, 8, all)
	all <- &redis.Message{Payload: `{"tag_id":2}`}
	if got := next(t, free); got != `{"tag_id":2}` {
		t.Fatalf("without limits: %s", got)
	}
	time.Sleep(3 * wsRecheckEvery)
	if open.Err() != nil {
		t.Fatal("closed for no reason")
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_sites VALUES (8, 1)`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-open.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a connection opened without limits went on after they were set")
	}

	// The password is changed: the connections of the old session end.
	_, open = feedOf(t, db, 8, make(chan *redis.Message))
	version.Store(1)
	select {
	case <-open.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the connection of a retired session went on")
	}
}
