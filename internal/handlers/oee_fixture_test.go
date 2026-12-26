package handlers

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	appdb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// The tags of a line in the tests' historian: the pump is what runs.
const (
	runTag      = 3 // BOOL
	producedTag = 4 // DINT
	goodTag     = 7 // DINT
)

// oeeFixture is the OEE over a database of its own: the plant is in Rome.
type oeeFixture struct {
	*historyAPI
	h *OEEHandler
}

func newOEE(t *testing.T) *oeeFixture {
	t.Helper()
	t.Setenv("OPENEDGE_OEE_OVERVIEW_TTL", "0")
	d := historytest.New(t)
	for _, q := range []string{
		`UPDATE organizations SET timezone = 'Europe/Rome'`,
		`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, '7', 'good', 'DINT')`,
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN DEFAULT true, org_id INT)`,
		`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, title TEXT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ, org_id INT)`,
		`CREATE TABLE downtime_reasons (id SERIAL PRIMARY KEY, category TEXT)`,
		`CREATE TABLE downtime_events (id SERIAL PRIMARY KEY, org_id INT, asset_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ, reason_id INT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, severity TEXT, message TEXT, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`,
		`INSERT INTO downtime_reasons (category) VALUES ('planned'), ('unplanned')`,
		`INSERT INTO asset_tags VALUES (1, 3), (1, 4)`,
		`CREATE TABLE oee_profiles (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL, description TEXT, area_id INT, gateway_id INT,
			run_time_tag_id INT, produced_tag_id INT, good_tag_id INT, target_pieces_per_hour FLOAT8 DEFAULT 0, window_minutes INT NOT NULL DEFAULT 480,
			target_oee FLOAT8 DEFAULT 85, display_order INT DEFAULT 0, enabled BOOLEAN NOT NULL DEFAULT true, updated_at TIMESTAMPTZ,
			respect_shifts BOOLEAN DEFAULT true, respect_maintenance BOOLEAN DEFAULT true, availability_mode TEXT DEFAULT 'values')`,
		`CREATE TABLE oee_history (id BIGSERIAL PRIMARY KEY, profile_id INT REFERENCES oee_profiles(id) ON DELETE CASCADE, org_id INT,
			bucket_start TIMESTAMPTZ NOT NULL, bucket_size TEXT NOT NULL,
			oee FLOAT8 NOT NULL, availability FLOAT8 NOT NULL, performance FLOAT8 NOT NULL, quality FLOAT8 NOT NULL,
			planned_min FLOAT8 DEFAULT 0, downtime_min FLOAT8 DEFAULT 0, pieces_produced FLOAT8 DEFAULT 0, pieces_good FLOAT8 DEFAULT 0,
			shift_id INT, created_at TIMESTAMPTZ DEFAULT now(), UNIQUE (profile_id, bucket_start, bucket_size))`,
		`CREATE UNIQUE INDEX ON oee_history (org_id, bucket_start, bucket_size) WHERE profile_id IS NULL AND org_id IS NOT NULL`,
		`CREATE UNIQUE INDEX ON oee_history (bucket_start, bucket_size) WHERE profile_id IS NULL AND org_id IS NULL`,
		`CREATE TABLE oee_loss_categories (id SERIAL PRIMARY KEY, code TEXT UNIQUE, loss_pillar TEXT, display_label TEXT, color TEXT)`,
		`INSERT INTO oee_loss_categories (code, loss_pillar, display_label, color) VALUES ('breakdown', 'availability', 'Guasti', '#111111'),
			('setup', 'availability', 'Cambio formato', '#222222'), ('minor_stop', 'performance', 'Micro-fermi', '#333333')`,
		`CREATE TABLE oee_loss_events (id BIGSERIAL PRIMARY KEY, profile_id INT, category_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ,
			duration_min FLOAT8, source TEXT, source_ref BIGINT, notes TEXT, UNIQUE (profile_id, source, source_ref))`,
		`CREATE TABLE oee_alert_rules (id SERIAL PRIMARY KEY, org_id INT, profile_id INT, name TEXT, metric TEXT, op TEXT, threshold FLOAT8,
			sustained_minutes INT, severity TEXT, enabled BOOLEAN DEFAULT true, last_notified_at TIMESTAMPTZ, last_state TEXT DEFAULT 'normal',
			created_at TIMESTAMPTZ DEFAULT now(), updated_at TIMESTAMPTZ DEFAULT now())`,
	} {
		d.Exec(q)
	}
	// Twice: a server that starts again finds them there.
	appdb.MigrateOEE(context.Background(), d.DB)
	appdb.MigrateOEE(context.Background(), d.DB)

	h := NewOEEHandler(d.DB)
	hist, losses := NewOEEHistoryHandler(d.DB, h), NewLossesHandler(d.DB, h)
	export := NewOEEExportHandler(d.DB, h, losses)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		var u login
		if json.Unmarshal([]byte(c.GetHeader("X-Test")), &[]any{&u.org, &u.user, &u.name, &u.role}) != nil {
			return
		}
		claims := jwt.MapClaims{"role": u.role, "user_id": float64(u.user), "username": u.name}
		if u.org > 0 {
			claims["org_id"] = float64(u.org)
			c.Set(middleware.ContextKeyOrganizationID, u.org)
		}
		c.Set(middleware.UserKey, claims)
	})
	g := r.Group("/api/oee")
	g.GET("", h.Snapshot)
	g.GET("/history", h.History)
	g.GET("/test-tag/:id", h.TestTag)
	g.GET("/hierarchy", h.Hierarchy)
	g.GET("/profiles", h.ListProfiles)
	g.GET("/profiles/:id/history", h.ProfileHistory)
	g.POST("/profiles", h.CreateProfile)
	g.PUT("/profiles/:id", h.UpdateProfile)
	g.DELETE("/profiles/:id", h.DeleteProfile)
	g.GET("/history-v2", hist.History)
	g.GET("/by-shift", hist.ByShift)
	g.POST("/recompute", hist.Recompute)
	g.GET("/loss-tree", losses.LossTree)
	g.GET("/profiles/:id/reliability", losses.MTBFMTTR)
	g.GET("/export/history.csv", export.ExportHistoryCSV)
	g.GET("/export/by-shift.csv", export.ExportByShiftCSV)
	g.GET("/export/losses.csv", export.ExportLossTreeCSV)
	g.GET("/export/profiles.csv", export.ExportProfilesCSV)
	return &oeeFixture{historyAPI: &historyAPI{DB: d, r: r}, h: h}
}

// rome is an instant on the plant's clock.
func rome(t *testing.T, s string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// runs records when the run tag changes: on, off, on... from the first
// instant.
func (f *oeeFixture) runs(tag int, changes ...time.Time) {
	f.T.Helper()
	for i, at := range changes {
		f.Put(tag, at, float64((i+1)%2))
	}
}

// profile makes one of organization 1 and answers its id.
func (f *oeeFixture) profile(name string, run, produced, good int, pph float64) int {
	f.T.Helper()
	var id int
	if err := f.QueryRowContext(context.Background(), `
		INSERT INTO oee_profiles (org_id, name, area_id, run_time_tag_id, produced_tag_id, good_tag_id, target_pieces_per_hour)
		VALUES (1, $1, 1, NULLIF($2, 0), NULLIF($3, 0), NULLIF($4, 0), $5) RETURNING id`, name, run, produced, good, pph).Scan(&id); err != nil {
		f.T.Fatal(err)
	}
	return id
}

// shift adds one of organization 1.
func (f *oeeFixture) shift(name, from, to, weekdays string) {
	f.T.Helper()
	f.Exec(`INSERT INTO shifts (name, start_time, end_time, weekdays, org_id) VALUES ($1, $2, $3, $4, 1)`, name, from, to, weekdays)
}

// near checks a figure to a millionth; want NaN is a figure that must not be
// there.
func near(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	switch {
	case math.IsNaN(want):
		if got != nil {
			t.Errorf("%s: %v, want none", what, *got)
		}
	case got == nil:
		t.Errorf("%s: none, want %v", what, want)
	case math.Abs(*got-want) > 1e-6*max(1, math.Abs(want)):
		t.Errorf("%s: %v, want %v", what, *got, want)
	}
}

func intRef(i int) *int { return &i }
