package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/redis/go-redis/v9"
)

// shadowStore is a Redis that counts how often it is asked.
type shadowStore struct {
	values map[string]string
	trips  int
	down   bool
}

func (s *shadowStore) Get(string) (string, error)     { return "", errors.New("one key at a time") }
func (s *shadowStore) Subscribe(string) *redis.PubSub { return nil }
func (s *shadowStore) GetMany(keys []string) (map[string]string, error) {
	s.trips++
	if s.down {
		return nil, errors.New("connection refused")
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := s.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

// Against a real Postgres (OPENEDGE_TEST_DSN, wiped): the last values of an
// organization's tags in one call, from Redis and, for the tags it does not
// have, from the history.
func TestShadowBatchAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// One connection: a query of its own for each tag while the list of the
	// tags is being read would wait for ever.
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().Truncate(time.Second)
	for _, q := range []string{
		`DROP TABLE IF EXISTS tag_history, tags, gateways, areas, sites, organizations CASCADE`,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, connection_config JSONB)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value DOUBLE PRECISION, source TEXT, quality SMALLINT NOT NULL DEFAULT 0, text_value TEXT)`,
		`INSERT INTO organizations (name) VALUES ('Acque'), ('Beta')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'S1'), (2, 'B1')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'A'), (2, 'B')`,
		`INSERT INTO gateways (area_id, name, connection_config) VALUES (1, 'g1', '{}'), (1, 'g2', '{"stale_after_minutes": 5}'), (2, 'b1', '{}')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'live'), (2, 'silent'), (1, 'from history'), (1, 'offline'), (1, 'never'), (3, 'of Beta'), (1, 'text')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES
		($1::timestamptz - INTERVAL '1 hour', 1, 99), ($1::timestamptz - INTERVAL '2 hours', 3, 7), ($1::timestamptz - INTERVAL '1 hour', 3, 8.5),
		($1::timestamptz - INTERVAL '2 hours', 4, 5), ($1::timestamptz, 6, 1)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, quality) VALUES ($1::timestamptz - INTERVAL '1 hour', 4, 2)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, quality, text_value) VALUES
		($1::timestamptz - INTERVAL '1 hour', 7, 0, 'pane'), ($1::timestamptz + INTERVAL '1 year', 7, 0, 'domani')`, now); err != nil {
		t.Fatal(err)
	}

	store := &shadowStore{values: map[string]string{
		"tag_shadow:1": fmt.Sprintf(`{"tag_id":1,"value":21.5,"quality":0,"ts":%d,"source":"live"}`, now.UnixMilli()),
		"tag_shadow:2": fmt.Sprintf(`{"tag_id":2,"value":true,"quality":0,"ts":%d,"source":"live"}`, now.Add(-10*time.Minute).UnixMilli()),
	}}
	ask := func(org int, query string) map[int]TagShadowResponse {
		t.Helper()
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/tags/shadows"+query, http.NoBody)
		if org > 0 {
			c.Set(middleware.ContextKeyOrganizationID, org)
		}
		NewTagsHandler(db, nil, store).GetShadowBatch(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var list []TagShadowResponse
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		got := map[int]TagShadowResponse{}
		for _, s := range list {
			got[s.TagID] = s
		}
		return got
	}
	hourAgo := now.Add(-time.Hour).UnixMilli()
	want := map[int]TagShadowResponse{
		1: {TagID: 1, Value: 21.5, Quality: 0, Ts: now.UnixMilli(), Source: "live"},
		2: {TagID: 2, Value: true, Quality: 2, Ts: now.Add(-10 * time.Minute).UnixMilli(), Source: "historic"},
		3: {TagID: 3, Value: 8.5, Quality: 1, Ts: hourAgo, Source: "historic"},
		4: {TagID: 4, Value: 5.0, Quality: 2, Ts: hourAgo, Source: "historic"},
		5: {TagID: 5, Source: "unknown"},
		7: {TagID: 7, Value: "pane", Quality: 1, Ts: hourAgo, Source: "historic"},
	}
	check := func(what string, got, want map[int]TagShadowResponse) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: %d tags, want %d: %+v", what, len(got), len(want), got)
		}
		for id, w := range want {
			if got[id] != w {
				t.Errorf("%s: tag %d is %+v, want %+v", what, id, got[id], w)
			}
		}
	}
	check("the organization", ask(1, ""), want)
	if store.trips != 1 {
		t.Errorf("Redis asked %d times for the tags", store.trips)
	}
	check("one gateway", ask(1, "?gateway_id=2"), map[int]TagShadowResponse{2: want[2]})

	check("no organization", ask(0, ""), nil)

	store.down = true
	want[1] = TagShadowResponse{TagID: 1, Value: 99.0, Quality: 1, Ts: hourAgo, Source: "historic"}
	want[2] = TagShadowResponse{TagID: 2, Source: "unknown"}
	check("without Redis", ask(1, ""), want)
}
