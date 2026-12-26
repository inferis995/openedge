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
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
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
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, data_type TEXT DEFAULT 'REAL')`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value DOUBLE PRECISION, source TEXT, quality SMALLINT NOT NULL DEFAULT 0, text_value TEXT)`,
		`INSERT INTO organizations (name) VALUES ('Acque'), ('Beta')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'S1'), (2, 'B1')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'A'), (2, 'B')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'g1'), (1, 'g2'), (2, 'b1')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'live'), (2, 'silent'), (1, 'from history'), (1, 'offline'), (1, 'never'), (3, 'of Beta'), (1, 'text'), (1, 'running')`,
		`UPDATE tags SET data_type = 'BOOL' WHERE alias = 'running'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES
		($1::timestamptz - INTERVAL '1 hour', 1, 99), ($1::timestamptz - INTERVAL '2 hours', 3, 7), ($1::timestamptz - INTERVAL '1 hour', 3, 8.5),
		($1::timestamptz - INTERVAL '2 hours', 4, 5), ($1::timestamptz, 6, 1),
		($1::timestamptz - INTERVAL '1 hour', 8, 1)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, quality) VALUES ($1::timestamptz - INTERVAL '1 hour', 4, 2)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, quality, text_value) VALUES
		($1::timestamptz - INTERVAL '1 hour', 7, 0, 'pane'), ($1::timestamptz + INTERVAL '1 year', 7, 0, 'domani')`, now); err != nil {
		t.Fatal(err)
	}

	tenAgo := now.Add(-10 * time.Minute).UnixMilli()
	store := &shadowStore{values: map[string]string{
		livevalue.Key(1): fmt.Sprintf(`{"v":21.5,"q":0,"ts":%d,"tag_id":1}`, now.UnixMilli()),
		livevalue.Key(2): fmt.Sprintf(`{"v":true,"q":2,"qr":"comm_failure","ts":%d,"tag_id":2}`, tenAgo),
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
		NewTagsHandler(db, nil, store, nil).GetShadowBatch(c)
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
	unknown := func(id int) TagShadowResponse {
		return TagShadowResponse{TagID: id, Quality: models.QualityBad, Reason: models.ReasonNoData, Source: SourceUnknown}
	}
	stored := func(id int, v any) TagShadowResponse {
		return TagShadowResponse{TagID: id, Value: v, Quality: models.QualityUncertain, Reason: models.ReasonStale, Ts: hourAgo, Source: SourceHistoric}
	}
	want := map[int]TagShadowResponse{
		1: {TagID: 1, Value: 21.5, Ts: now.UnixMilli(), Source: SourceLive},
		2: {TagID: 2, Value: true, Quality: models.QualityBad, Reason: models.ReasonComm, Ts: tenAgo, Source: SourceLive},
		3: stored(3, 8.5),
		4: {TagID: 4, Value: 5.0, Quality: models.QualityBad, Reason: models.ReasonStale, Ts: hourAgo, Source: SourceHistoric},
		5: unknown(5),
		7: stored(7, "pane"),
		8: stored(8, true), // a BOOL tag, kept as 1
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

	check("the tags named, and none of another organization", ask(1, "?ids=1,3,6"), map[int]TagShadowResponse{1: want[1], 3: want[3]})
	check("no organization", ask(0, ""), nil)

	store.down = true
	want[1], want[2] = stored(1, 99.0), unknown(2)
	check("without Redis", ask(1, ""), want)
}
