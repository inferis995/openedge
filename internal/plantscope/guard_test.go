package plantscope

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
)

// The plant of the tests: organization 1 has the sites 1 (areas 11, 12), 2
// (area 21) and 3 (no area); organization 2 the site 4 (area 41). Each area
// has a gateway ten times its number, and each gateway two tags: 1101 and
// 1102 are of gateway 110, area 11.
//
// The users: 1 without limits; 2 limited to site 1; 3 to area 11; 4 to site 2
// and area 11, which is nothing; 5 a global administrator with limits left
// over; 6 to site 1 and the areas 11 and 21, which is 11; 7 to site 3.
func plant(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("plantscope_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		if _, err := admin.ExecContext(context.Background(), `DROP DATABASE `+name+` WITH (FORCE)`); err != nil {
			t.Logf("drop: %v", err)
		}
		_ = admin.Close()
	})
	for _, q := range []string{
		`CREATE TABLE users (id INT PRIMARY KEY, org_id INT, username TEXT GENERATED ALWAYS AS ('user ' || id::text) STORED)`,
		`CREATE TABLE sites (id INT PRIMARY KEY, org_id INT)`,
		`CREATE TABLE areas (id INT PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id INT PRIMARY KEY, area_id INT)`,
		`CREATE TABLE tags (id INT PRIMARY KEY, gateway_id INT)`,
		`CREATE TABLE user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE user_areas (user_id INT, area_id INT)`,
		`CREATE TABLE alarm_events (id INT PRIMARY KEY, tag_id INT)`,
		`CREATE TABLE trend_notes (id INT PRIMARY KEY, tag_id INT)`,
		`INSERT INTO trend_notes VALUES (1, 1101), (2, 2101), (3, NULL)`,
		`CREATE TABLE recipe_values (recipe_id INT, tag_id INT, value FLOAT)`,
		`CREATE TABLE sequences (id INT PRIMARY KEY, definition JSONB)`,
		`CREATE TABLE synoptics (id INT PRIMARY KEY, site_id INT, layout JSONB)`,
		`CREATE TABLE assets (id INT PRIMARY KEY, area_id INT, state_tag_id INT)`,
		`CREATE TABLE batch_recipe_versions (recipe_id INT, procedure JSONB)`,
		`INSERT INTO assets VALUES (1, 11, NULL), (2, 21, NULL), (3, NULL, 2101)`,
		`CREATE TABLE oee_profiles (id INT PRIMARY KEY, area_id INT, produced_tag_id INT)`,
		`INSERT INTO users VALUES (1, 1), (2, 1), (3, 1), (4, 1), (5, NULL), (6, 1), (7, 1)`,
		`INSERT INTO sites VALUES (1, 1), (2, 1), (3, 1), (4, 2)`,
		`INSERT INTO areas VALUES (11, 1), (12, 1), (21, 2), (41, 4)`,
		`INSERT INTO gateways SELECT id * 10, id FROM areas`,
		`INSERT INTO gateways VALUES (999, NULL)`,
		`INSERT INTO tags SELECT id * 10 + n, id FROM gateways, generate_series(1, 2) n`,
		`INSERT INTO user_sites VALUES (2, 1), (4, 2), (5, 1), (6, 1), (7, 3)`,
		`INSERT INTO user_areas VALUES (3, 11), (4, 11), (5, 11), (6, 11), (6, 21)`,
		`INSERT INTO alarm_events VALUES (1, 1101), (2, 2101), (3, NULL)`,
		`INSERT INTO recipe_values VALUES (1, 1101, 5), (2, 1101, 5), (2, 2101, 6), (3, 2101, 7)`,
		`INSERT INTO sequences VALUES (1, '{"steps": [{"tag_id": 1101}]}'), (2, '{"steps": [{"tag_id": 1101}, {"tag_id": 1201}]}'),
			(3, '{"steps": [{"tag_id": 1201}]}'), (4, '{"steps": []}'), (5, '{"steps": [{"tag_id": 77777}]}')`,
		`INSERT INTO synoptics VALUES (1, 1, '[{"tagId": 1101}, {"tagId": 1201}]'), (2, 1, '[{"tagId": 1201}]'), (3, 2, '[]'), (4, 1, '[]')`,
		`INSERT INTO oee_profiles VALUES (1, NULL, 1101), (2, 21, NULL)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func keys(m map[int]bool) string {
	return strings.Trim(fmt.Sprint(slices.Sorted(maps.Keys(m))), "[]")
}

func TestLoad(t *testing.T) {
	db := plant(t)
	for _, tc := range []struct {
		user               int
		limited            bool
		sites, full, areas string
		tags               string
	}{
		{user: 1},
		{user: 5},
		{user: 2, limited: true, sites: "1", full: "1", areas: "11 12", tags: "1101 1102 1201 1202"},
		{user: 3, limited: true, sites: "1", full: "3", areas: "11", tags: "1101 1102"},
		{user: 4, limited: true, sites: "", full: "", areas: "", tags: ""},
		{user: 6, limited: true, sites: "1", full: "", areas: "11", tags: "1101 1102"},
		{user: 7, limited: true, sites: "3", full: "3", areas: "", tags: ""},
		{user: 99, limited: true},
	} {
		s, err := Load(t.Context(), db, tc.user)
		if err != nil {
			t.Fatal(err)
		}
		if s.Limited() != tc.limited {
			t.Fatalf("user %d: limited %v", tc.user, s.Limited())
		}
		tags, err := s.TagIDs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !tc.limited {
			if tags != nil || !s.Area(41) || !s.Site(4) || s.UserID() != 0 || s.Areas("a")+s.Sites("s")+s.Tags("t")+s.Row("a", "g", "t") != "TRUETRUETRUETRUE" {
				t.Errorf("user %d is limited after all", tc.user)
			}
			continue
		}
		if keys(s.sites) != tc.sites || keys(s.areas) != tc.areas || keys(tags) != tc.tags || s.UserID() != tc.user {
			t.Errorf("user %d: sites %s, areas %s, tags %s", tc.user, keys(s.sites), keys(s.areas), keys(tags))
		}
		if keys(s.full) != tc.full {
			t.Errorf("user %d has every area of the sites %s, want %s", tc.user, keys(s.full), tc.full)
		}
		if s.Area(41) || s.Site(4) {
			t.Errorf("user %d reaches another organization", tc.user)
		}
	}
}

// Deleting the only thing an account is limited to would leave it without
// limits.
func TestWhoWouldBeFreed(t *testing.T) {
	db := plant(t)
	ask := func(f func(context.Context, DB, int) ([]string, error), id int) string {
		t.Helper()
		names, err := f(t.Context(), db, id)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(names, ", ")
	}
	for id, want := range map[int]string{
		1: "user 2, user 3, user 4, user 5, user 6", // 3: its one area is in there
		2: "user 4",                                 // 6 keeps the area 11
		3: "user 7",
		4: "",
	} {
		if got := ask(FreedWithoutSite, id); got != want {
			t.Errorf("without the site %d: %q, want %q", id, got, want)
		}
	}
	for id, want := range map[int]string{11: "user 3, user 4, user 5", 12: "", 21: ""} {
		if got := ask(FreedWithoutArea, id); got != want {
			t.Errorf("without the area %d: %q, want %q", id, got, want)
		}
	}
}

// The conditions a query is narrowed with, on the database.
func TestConditions(t *testing.T) {
	db := plant(t)
	ask := func(s *Scope, query string) string {
		t.Helper()
		var out sql.NullString
		if err := db.QueryRowContext(t.Context(), query).Scan(&out); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return out.String
	}
	for _, tc := range []struct {
		user                      int
		tags, sites, events, rows string
	}{
		{3, "1101 1102", "1", "1 3", "1 2 5"},
		{2, "1101 1102 1201 1202", "1", "1 3", "1 2 5"},
		{4, "", "", "3", "5"},
	} {
		s, err := Load(t.Context(), db, tc.user)
		if err != nil {
			t.Fatal(err)
		}
		if got := ask(s, `SELECT string_agg(id::text, ' ' ORDER BY id) FROM tags WHERE `+s.Tags("id")); got != tc.tags {
			t.Errorf("user %d: tags %q", tc.user, got)
		}
		if got := ask(s, `SELECT string_agg(id::text, ' ' ORDER BY id) FROM sites WHERE `+s.Sites("id")); got != tc.sites {
			t.Errorf("user %d: sites %q", tc.user, got)
		}
		if got := ask(s, `SELECT string_agg(id::text, ' ' ORDER BY id) FROM alarm_events WHERE `+s.Row("", "", "tag_id")); got != tc.events {
			t.Errorf("user %d: alarms %q", tc.user, got)
		}
		if got := ask(s, `SELECT string_agg(n::text, ' ' ORDER BY n) FROM (VALUES (1, 11, NULL::int, NULL::int), (2, NULL, 110, 1101),
			(3, 11, 210, NULL), (4, 21, NULL, 1101), (5, NULL, NULL, NULL)) v(n, area, gw, tag) WHERE `+s.Row("area", "gw", "tag")); got != tc.rows {
			t.Errorf("user %d: rows %q", tc.user, got)
		}
	}
	s, err := Load(t.Context(), db, 3)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int]bool{1: true, 2: false, 3: false, 4: true} {
		if mine, err := s.MaySee(t.Context(), "assets", id); err != nil || mine != want {
			t.Errorf("the machine %d: %v %v", id, mine, err)
		}
	}
	if mine, err := s.MaySee(t.Context(), "nothing", 1); err == nil || mine {
		t.Errorf("a table nobody knows how to read: %v %v", mine, err)
	}
	if mine, err := (*Scope)(nil).MaySee(t.Context(), "nothing", 1); err != nil || !mine {
		t.Errorf("no limits: %v %v", mine, err)
	}
	if s.WholeSite(1) || !(*Scope)(nil).WholeSite(1) {
		t.Error("the area 11 is not the whole site 1")
	}
	if out, err := s.Outside(t.Context(), 1101, 1201, 2101, 4101, 9991, 77777); err != nil || fmt.Sprint(out) != "[1201 2101 4101 9991]" {
		t.Errorf("outside: %v %v", out, err)
	}
}

// server answers with the Guard in front; user is read from a header.
func server(t *testing.T, db DB) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal"})
	}))
	r.Use(Guard(db, func(c *gin.Context) (int, bool) {
		id, ok := number(c.GetHeader("User"))
		return id, ok
	}))
	return r
}

type call struct {
	name, method, path, body string
	contentType              string
	user                     int // 3 when not said
	status                   int
	want                     string // the answer, or a part of it
	not                      string // what must not be in it
}

func (tc *call) check(t *testing.T, r http.Handler) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(tc.body))
	if tc.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if tc.contentType != "" {
		req.Header.Set("Content-Type", tc.contentType)
	}
	user := tc.user
	if user == 0 {
		user = 3
	}
	req.Header.Set("User", fmt.Sprint(user))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	got := w.Body.String()
	if l := w.Header().Get("Content-Length"); l != "" && l != fmt.Sprint(len(got)) {
		t.Errorf("%s: %s bytes announced, %d sent", tc.name, l, len(got))
	}
	if w.Code != tc.status || !strings.Contains(got, tc.want) || tc.not != "" && strings.Contains(got, tc.not) {
		t.Errorf("%s (%s %s %s): %d %s", tc.name, tc.method, tc.path, tc.body, w.Code, got)
	}
}

// What a request names is checked before the handler sees it.
func TestRequests(t *testing.T) {
	r := server(t, plant(t))
	reached := func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		c.JSON(http.StatusOK, gin.H{"reached": string(body)})
	}
	for _, path := range []string{"/api/tags/:id", "/api/gateways/:id", "/api/sites/:id", "/api/areas/:id", "/api/recipes/:id", "/api/alarms/:id",
		"/api/sequences/:id", "/api/synoptics/:id"} {
		r.GET(path, reached)
		r.POST(path+"/act", reached)
	}
	r.GET("/api/tags", reached)
	r.POST("/api/tags", reached)
	r.POST("/api/sites", reached)
	r.POST("/api/batches", reached)
	r.DELETE("/api/history/notes/:id", reached)
	r.POST("/api/alarms/acknowledge", reached)
	r.POST("/api/automation/run", reached)
	r.GET("/api/energy/balance", reached)
	r.GET("/api/reports/monthly", reached)
	r.GET("/api/not-classified", reached)
	r.POST("/api/i3x/v1/properties/values", reached)
	r.GET("/api/i3x/v1/equipment/:id/properties/:propId", reached)

	form := func(fields map[string]string) (body, contentType string) {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		for k, v := range fields {
			_ = w.WriteField(k, v)
		}
		_ = w.Close()
		return b.String(), w.FormDataContentType()
	}
	otherForm, otherType := form(map[string]string{"tag_id": "2101"})
	ownForm, ownType := form(map[string]string{"tag_id": "1101"})

	for _, tc := range []call{
		{name: "an own tag", method: "GET", path: "/api/tags/1101", status: 200, want: "reached"},
		{name: "a tag of another area", method: "GET", path: "/api/tags/1201", status: 404, want: "not found"},
		{name: "a tag of another area, no limits", user: 1, method: "GET", path: "/api/tags/2101", status: 200, want: "reached"},
		{name: "a note on an own tag", method: "DELETE", path: "/api/history/notes/1", status: 200, want: "reached"},
		{name: "a note on a tag of another area", method: "DELETE", path: "/api/history/notes/2", status: 404},
		{name: "a note on no tag", method: "DELETE", path: "/api/history/notes/3", status: 200, want: "reached"},
		{name: "a tag that is not there", method: "GET", path: "/api/tags/5", status: 200, want: "reached"},
		{name: "a gateway with no area", method: "GET", path: "/api/gateways/999", status: 404},
		{name: "a command to another area", method: "POST", path: "/api/gateways/210/act", body: `{}`, status: 404},
		{name: "the site of the area", method: "GET", path: "/api/sites/1", status: 200},
		{name: "another site", method: "GET", path: "/api/sites/2", status: 404},
		{name: "the other area of the site", method: "GET", path: "/api/areas/12", status: 404},
		{name: "with the whole site", user: 2, method: "GET", path: "/api/areas/12", status: 200},
		{name: "somebody who is left with nothing", user: 4, method: "GET", path: "/api/tags/1101", status: 404},
		{name: "a user deleted since", user: 99, method: "GET", path: "/api/tags/1101", status: 404},

		{name: "an alarm of the area", method: "GET", path: "/api/alarms/1", status: 200},
		{name: "an alarm of another area", method: "GET", path: "/api/alarms/2", status: 404},
		{name: "an alarm of no tag", method: "GET", path: "/api/alarms/3", status: 200},
		{name: "alarms by list", method: "POST", path: "/api/alarms/acknowledge", body: `{"ids": [1, 2]}`, status: 403, want: Refused},
		{name: "alarms by list, own", method: "POST", path: "/api/alarms/acknowledge", body: `{"ids": [1, 3]}`, status: 200},
		{name: "a recipe of the area", method: "POST", path: "/api/recipes/1/act", status: 200},
		{name: "a recipe that writes elsewhere too", method: "POST", path: "/api/recipes/2/act", status: 403, want: Refused},
		{name: "a recipe of elsewhere", method: "POST", path: "/api/recipes/3/act", status: 404},

		{name: "a sequence that runs elsewhere too", method: "GET", path: "/api/sequences/2", status: 403, want: Refused},
		{name: "a sequence of elsewhere", method: "GET", path: "/api/sequences/3", status: 404},
		{name: "a sequence of nothing", method: "GET", path: "/api/sequences/4", status: 200},
		{name: "a drawing in part", method: "GET", path: "/api/synoptics/1", status: 200},
		{name: "changing a drawing in part", method: "POST", path: "/api/synoptics/1/act", status: 403, want: Refused},
		{name: "a drawing of the area next door", method: "GET", path: "/api/synoptics/2", status: 404},
		{name: "a drawing of another site", method: "GET", path: "/api/synoptics/3", status: 404},

		{name: "the filter of a list", method: "GET", path: "/api/tags?area_id=21", status: 404},
		{name: "a list in the address", method: "GET", path: "/api/tags?tag_ids=1101,2101", status: 403},
		{name: "own in the address", method: "GET", path: "/api/tags?tag_ids=1101,1102", status: 200},
		{name: "the same parameter twice", method: "GET", path: "/api/tags?tag_id=1101&tag_id=2101", status: 403},

		{name: "the body arrives whole", method: "POST", path: "/api/tags", body: `{"gateway_id": 110, "alias": "x"}`, status: 200, want: `{\"gateway_id\": 110, \"alias\": \"x\"}`},
		{name: "a body naming another area", method: "POST", path: "/api/tags", body: `{"gateway_id": 210}`, status: 403, want: Refused},
		{name: "in another case", method: "POST", path: "/api/tags", body: `{"Gateway_ID": 210}`, status: 403},
		{name: "two spellings of one field", method: "POST", path: "/api/tags", body: `{"gateway_id": 210, "GATEWAY_ID": 110}`, status: 403},
		{name: "the same field twice", method: "POST", path: "/api/tags", body: `{"gateway_id": 210, "gateway_id": 110}`, status: 400, want: "twice"},
		{name: "deep in the body", method: "POST", path: "/api/tags", body: `{"steps": [{"actions": [{"tag_id": 2101}]}]}`, status: 403},
		{name: "called something else", method: "POST", path: "/api/tags", body: `{"gateway_id": 210}`, contentType: "text/plain", status: 403},
		{name: "with no type", method: "POST", path: "/api/tags", body: `{"gateway_id": 210}`, contentType: "application/x-www-form-urlencoded", status: 403},
		{name: "a form", method: "POST", path: "/api/tags", body: `gateway_id=210`, contentType: "application/x-www-form-urlencoded", status: 403},
		{name: "a form, own", method: "POST", path: "/api/tags", body: `gateway_id=110`, contentType: "application/x-www-form-urlencoded", status: 200},
		{name: "a form in parts", method: "POST", path: "/api/tags", body: otherForm, contentType: otherType, status: 403},
		{name: "a form in parts, own", method: "POST", path: "/api/tags", body: ownForm, contentType: ownType, status: 200},
		{name: "not JSON", method: "POST", path: "/api/tags", body: `{"gateway_id": `, status: 200, want: "reached"},
		{name: "after the first document", method: "POST", path: "/api/tags", body: `{"gateway_id": 110} {"gateway_id": 210}`, status: 400},
		{name: "rubbish after the document", method: "POST", path: "/api/tags", body: `{"gateway_id": 110} x`, status: 400},
		// Handlers read JSON whatever the type says; the Guard must not read less than them.
		{name: "JSON called a form in parts", method: "POST", path: "/api/tags", body: `{"gateway_id": 210}`, contentType: "multipart/form-data", status: 400, not: "reached"},
		{name: "JSON called parts of something", method: "POST", path: "/api/tags", body: `{"gateway_id": 210}`, contentType: "multipart/mixed; boundary=x", status: 400, not: "reached"},
		{name: "JSON called a form with parts", method: "POST", path: "/api/tags", body: `{"gateway_id": 210}`, contentType: "multipart/form-data; boundary=x", status: 400, not: "reached"},
		{name: "JSON after the form", method: "POST", path: "/api/tags", body: ownForm + `{"gateway_id": 210}`, contentType: ownType, status: 200, want: `{"reached":""}`},
		{name: "a document in a form", method: "POST", path: "/api/tags", body: `mapping=%7B%22gateway_id%22%3A+210%7D`, contentType: "application/x-www-form-urlencoded", status: 403},
		{name: "a document in a form, with a field twice", method: "POST", path: "/api/tags", body: `mapping=%7B%22a%22%3A1%2C%22a%22%3A2%7D`, contentType: "application/x-www-form-urlencoded", status: 400},
		{name: "a list in a form", method: "POST", path: "/api/alarms/acknowledge", body: `ids=1,2`, contentType: "application/x-www-form-urlencoded", status: 403},

		// Some handlers give the id to PostgreSQL as it is written, and these
		// are all the area 21, or the tag 2101, to it.
		{name: "an area in base 16", method: "GET", path: "/api/areas/0x15", status: 400, not: "reached"},
		{name: "an area with an underscore", method: "GET", path: "/api/areas/2_1", status: 400},
		{name: "an area with a sign", method: "GET", path: "/api/areas/+21", status: 400},
		{name: "an area with a zero", method: "GET", path: "/api/areas/021", status: 400},
		{name: "an area with a space", method: "GET", path: "/api/areas/%2021", status: 404},
		{name: "an area with a fraction", method: "GET", path: "/api/areas/21.0", status: 400},
		{name: "a filter in base 2", method: "GET", path: "/api/tags?area_id=0b10101", status: 400},
		{name: "one of a list in base 8", method: "GET", path: "/api/tags?tag_ids=1101,0o4065", status: 400},
		{name: "a filter that is none", method: "GET", path: "/api/tags?area_id=&site_id=all", status: 200},
		{name: "a total of a site, in base 16", user: 2, method: "GET", path: "/api/energy/balance?site_id=0x1", status: 403},
		{name: "in base 16 in the body", method: "POST", path: "/api/tags", body: `{"gateway_id": "0xD2"}`, status: 403},
		{name: "with an underscore in the body", method: "POST", path: "/api/tags", body: `{"gateway_id": "2_10"}`, status: 403},
		{name: "with a sign in the body", method: "POST", path: "/api/tags", body: `{"gateway_id": " +210 "}`, status: 403},

		{name: "alarms by target", method: "POST", path: "/api/alarms/acknowledge", body: `{"targets": [{"event_id": 1}, {"event_id": 2}]}`, status: 403, want: Refused},
		{name: "alarms by target, own", method: "POST", path: "/api/alarms/acknowledge", body: `{"targets": [{"event_id": 1}, {"event_id": 3}]}`, status: 200},
		{name: "a batch on a machine elsewhere", method: "POST", path: "/api/batches", body: `{"recipe_id": 9, "units": {"mixer": 1, "filler": 2}}`, status: 403, want: Refused},
		{name: "a batch on own machines", method: "POST", path: "/api/batches", body: `{"recipe_id": 9, "units": {"mixer": 1}}`, status: 200},

		{name: "a total of the organization", method: "GET", path: "/api/reports/monthly", status: 403, want: Refused},
		{name: "a total of the organization, no limits", user: 1, method: "GET", path: "/api/reports/monthly", status: 200},
		{name: "a global administrator", user: 5, method: "GET", path: "/api/reports/monthly", status: 200},
		{name: "a new site", method: "POST", path: "/api/sites", body: `{}`, status: 403},
		{name: "a route nobody classified", method: "GET", path: "/api/not-classified", status: 403},
		{name: "a total without a site", user: 2, method: "GET", path: "/api/energy/balance", status: 403},
		{name: "a total of a site", user: 2, method: "GET", path: "/api/energy/balance?site_id=1", status: 200},
		{name: "a total of a site seen in part", method: "GET", path: "/api/energy/balance?site_id=1", status: 403},
		{name: "a total of a site, and of another", user: 2, method: "GET", path: "/api/energy/balance?site_id=1&site_id=2", status: 403},

		{name: "i3X", method: "POST", path: "/api/i3x/v1/properties/values", body: `{"ids": ["tag-1101"]}`, status: 200},
		{name: "i3X, elsewhere", method: "POST", path: "/api/i3x/v1/properties/values", body: `{"ids": ["tag-1101", "tag-2101"]}`, status: 403},
		{name: "i3X without the prefix", method: "POST", path: "/api/i3x/v1/properties/values", body: `{"ids": ["2101"]}`, status: 403},
		{name: "i3X as a number", method: "POST", path: "/api/i3x/v1/properties/values", body: `{"ids": [2101]}`, status: 403},
		{name: "i3X address", method: "GET", path: "/api/i3x/v1/equipment/gw-110/properties/tag-2101", status: 403},
		{name: "i3X address, own", method: "GET", path: "/api/i3x/v1/equipment/gw-110/properties/1101", status: 200},
		{name: "i3X with a sign", method: "POST", path: "/api/i3x/v1/properties/values", body: `{"ids": ["tag-+2101"]}`, status: 403},
		{name: "i3X without the prefix, with a sign", method: "POST", path: "/api/i3x/v1/properties/values", body: `{"ids": ["+2101"]}`, status: 403},
		{name: "i3X address with a sign", method: "GET", path: "/api/i3x/v1/equipment/gw-110/properties/tag-+2101", status: 400},
		{name: "i3X address of an area with a zero", method: "GET", path: "/api/i3x/v1/equipment/area-021/properties/1101", status: 400},
		{name: "i3X address of the organization", method: "GET", path: "/api/i3x/v1/equipment/org-1/properties/1101", status: 200},
		{name: "i3X address, elsewhere", method: "GET", path: "/api/i3x/v1/equipment/210/properties/2101", status: 404},
	} {
		tc.check(t, r)
	}
}

// What an answer says of elsewhere is taken out of it.
func TestAnswers(t *testing.T) {
	r := server(t, plant(t))
	r.GET("/api/tags", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"data": []gin.H{{"tag_id": 1101, "name": "own"}, {"tag_id": 2101, "name": "other"}, {"tag_id": 88888, "name": "gone"}}})
	})
	r.GET("/api/areas", func(c *gin.Context) { c.JSON(http.StatusOK, []gin.H{{"id": 11}, {"id": 12, "name": "other"}}) })
	r.GET("/api/gateways/:id", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"gateway": gin.H{"id": 210, "name": "other"}, "area_id": 21})
	})
	r.GET("/api/alarms", func(c *gin.Context) {
		c.Header("Content-Length", "7")
		c.Data(http.StatusOK, "text/csv", []byte("other;1"))
	})
	r.GET("/api/alarms/active", func(c *gin.Context) {
		c.Header("Content-Length", "99")
		c.Data(http.StatusOK, "application/problem+json", []byte(`[{"tag_id":2101}]`))
	})
	r.GET("/api/batches", func(c *gin.Context) {
		c.Header("Content-Disposition", "attachment")
		c.Data(http.StatusOK, "text/csv", []byte("a;1"))
	})
	r.GET("/api/articles/:id", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"tag_id": 2101, "name": "other"}) })
	r.POST("/api/tags", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.PUT("/api/tags", func(c *gin.Context) {
		c.JSON(http.StatusConflict, gin.H{"error": "busy", "tag_id": 2101})
	})
	r.DELETE("/api/tags", func(c *gin.Context) {
		_, _ = c.Writer.WriteString(`{"half": `)
		panic("boom")
	})
	r.PATCH("/api/tags", func(c *gin.Context) { c.Data(http.StatusOK, "application/json", []byte(`{"cut`)) })
	names := func(c *gin.Context) {
		c.JSON(http.StatusOK, []gin.H{{"id": 1, "name": "one"}, {"id": 2, "name": "two"}, {"id": 3, "name": "three"}, {"id": 4, "name": "four"},
			{"id": 5, "name": "five"}, {"id": 6, "name": "six"}})
	}
	r.GET("/api/sequences", names)
	r.GET("/api/sequences/:id", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"sequence": gin.H{"id": 1}, "versions": []gin.H{{"id": 3, "name": "not a sequence"}}})
	})
	r.GET("/api/synoptics", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"items": []gin.H{{"id": 1, "site_id": 1, "layout": []gin.H{{"id": 3, "tagId": 1101}, {"id": 2, "tagId": 1201, "label": "other"}}},
			{"id": 2, "site_id": 1, "name": "other"}, {"id": 4, "site_id": 1, "name": "empty"}}, "total": 3})
	})
	r.GET("/api/sequence-runs", func(c *gin.Context) {
		c.JSON(http.StatusOK, []gin.H{{"id": 3, "sequence_id": 1}, {"id": 1, "sequence_id": 3, "name": "other"}})
	})
	r.GET("/api/automation/scenes", func(c *gin.Context) {
		c.JSON(http.StatusOK, []gin.H{{"name": "night", "steps": []gin.H{{"tag_id": 1101}, {"tag_id": 2101}}, "saved_values": gin.H{"1101": 5, "2101": 7}}})
	})
	r.GET("/api/oee", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": 2, "profiles": []gin.H{{"profile_id": 1}, {"profile_id": 2, "name": "other"}}, "best": gin.H{"profile_id": 2, "name": "other"}})
	})
	r.GET("/api/tags/:id", func(c *gin.Context) {
		s := From(c)
		c.JSON(http.StatusOK, gin.H{"limited": s.Limited(), "condition": s.Areas("area_id")})
	})

	for _, tc := range []call{
		{name: "rows of others", method: "GET", path: "/api/tags", status: 200, want: `{"data":[{"name":"own","tag_id":1101}]}`},
		{name: "no limits", user: 1, method: "GET", path: "/api/tags", status: 200, want: "gone"},
		{name: "rows by id", method: "GET", path: "/api/areas", status: 200, want: `[{"id":11}]`},
		{name: "an answer about elsewhere", method: "GET", path: "/api/gateways/110", status: 404, not: "other"},
		{name: "rows that are no more than a name", method: "GET", path: "/api/sequences", status: 200,
			want: `[{"id":1,"name":"one"},{"id":2,"name":"two"},{"id":4,"name":"four"},{"id":6,"name":"six"}]`},
		{name: "the ids below a row are not of its table", method: "GET", path: "/api/sequences/1", status: 200, want: "not a sequence"},
		{name: "rows under a key", method: "GET", path: "/api/synoptics", status: 200,
			want: `{"items":[{"id":1,"layout":[{"id":3,"tagId":1101}],"site_id":1},{"id":4,"name":"empty","site_id":1}],"total":3}`},
		{name: "rows that point at one", method: "GET", path: "/api/sequence-runs", status: 200, want: `[{"id":3,"sequence_id":1}]`},
		{name: "a field that points at one", method: "GET", path: "/api/oee", status: 200, want: `{"id":2,"profiles":[{"profile_id":1}]}`},
		{name: "values by tag", method: "GET", path: "/api/automation/scenes", status: 200,
			want: `[{"name":"night","saved_values":{"1101":5},"steps":[{"tag_id":1101}]}]`},
		{name: "a file nobody declared", method: "GET", path: "/api/alarms", status: 403, want: Refused, not: "other"},
		{name: "JSON by another name", method: "GET", path: "/api/alarms/active", status: 200, want: `[]`, not: "2101"},
		{name: "a declared file", method: "GET", path: "/api/batches", status: 200, want: "a;1"},
		{name: "JSON where files are declared", method: "GET", path: "/api/articles/1", status: 404, not: "other"},
		{name: "nothing to say", method: "POST", path: "/api/tags", body: `{}`, status: 204},
		{name: "a refusal passes as it is", method: "PUT", path: "/api/tags", body: `{}`, status: 409, want: "busy"},
		{name: "a handler that breaks", method: "DELETE", path: "/api/tags", status: 500, want: "internal", not: "half"},
		{name: "JSON that is not", method: "PATCH", path: "/api/tags", body: `{}`, status: 500, not: "cut"},
		{name: "what the handler is told", method: "GET", path: "/api/tags/1101", status: 200, want: `{"condition":"area_id IN (11)","limited":true}`},
		{name: "what the handler is told, no limits", user: 1, method: "GET", path: "/api/tags/1101", status: 200, want: `{"condition":"TRUE","limited":false}`},
	} {
		tc.check(t, r)
	}
}

// Without the limits nothing is answered: an account must not see more
// because the database is slow.
func TestTheLimitsCannotBeRead(t *testing.T) {
	db := plant(t)
	r := server(t, db)
	r.GET("/api/tags", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"reached": true}) })
	_ = db.Close()
	(&call{name: "database gone", method: "GET", path: "/api/tags", status: 503, want: "try again"}).check(t, r)
}

// The Guard runs once, whatever the groups a route is under.
func TestTheGuardRunsOnce(t *testing.T) {
	db := plant(t)
	r := server(t, db)
	r.Use(Guard(db, func(*gin.Context) (int, bool) { return 3, true }))
	n := 0
	r.GET("/api/tags", func(c *gin.Context) { n++; c.JSON(http.StatusOK, json.RawMessage(`[{"tag_id":2101}]`)) })
	(&call{name: "twice", method: "GET", path: "/api/tags", status: 200, want: "[]"}).check(t, r)
	if n != 1 {
		t.Errorf("the handler ran %d times", n)
	}
}
