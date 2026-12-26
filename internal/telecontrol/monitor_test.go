package telecontrol

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func gateway(t *testing.T, db *sql.DB) (id int) {
	t.Helper()
	if err := db.QueryRowContext(t.Context(), `WITH o AS (INSERT INTO organizations (name) VALUES ('Water') RETURNING id),
		s AS (INSERT INTO sites (org_id, name) SELECT id, 'Plant' FROM o RETURNING id),
		a AS (INSERT INTO areas (site_id, name) SELECT id, 'Pumps' FROM s RETURNING id)
		INSERT INTO gateways (area_id, name, driver_type, connection_config) SELECT id, 'RTU', 'IEC_104', '{}' FROM a RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// What the pages of a telecontrol gateway show is what the driver saw.
//
//nolint:gocyclo // one connection, from its start to its end
func TestMonitor(t *testing.T) {
	db := dbtest.Open(t)
	id := gateway(t, db)
	m := NewMonitor(db, id, "IEC_104", func() int64 { return 4096 })
	ctx, cancel := context.WithCancel(t.Context())
	kept := make(chan struct{})
	go func() { m.Keep(ctx, func() string { return "the spare is off" }); close(kept) }()
	link := func(ok func(l *Link) bool) Link {
		t.Helper()
		var l Link
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			var err error
			if l, _, err = LoadLink(t.Context(), db, id); err != nil {
				t.Fatal(err)
			}
			if ok(&l) {
				return l
			}
		}
		t.Fatalf("the link is %+v", l)
		return l
	}

	now := time.Now()
	source := now.Add(-3 * time.Second)
	m.Heard(now)
	m.Saw(&Point{Address: "1/1001", Kind: "sp", TypeName: "M_SP_TB_1", DataType: "BOOL", Value: 1, SourceTime: &source, SeenAt: now}, true)
	m.Saw(&Point{Address: "1/2001", Kind: "me_nc", TypeName: "M_ME_NC_1", DataType: "REAL", Value: math.NaN(), SeenAt: now}, false)
	m.Connected(true, "10.0.0.5:2404", "")
	if l := link(func(l *Link) bool { return l.Connected }); l.Address != "10.0.0.5:2404" || l.Events != 1 || l.LagMs == nil || *l.LagMs != 3000 ||
		l.SpoolBytes != 4096 || l.Info != "the spare is off" || l.LastRx == nil {
		t.Errorf("the link is %+v", l)
	}
	ahead := now.Add(time.Hour)
	m.Saw(&Point{Address: "1/1001", Kind: "sp", Value: 0, SourceTime: &ahead, SeenAt: now}, true)
	m.Connected(true, "", "")
	link(func(l *Link) bool { return strings.Contains(l.Info, "clock is 1h0m0s ahead") })

	asked := make(chan error)
	m.Discover(func(context.Context) error { return <-asked })
	link(func(l *Link) bool { return l.Discovery == "running" })
	m.Discover(func(context.Context) error { t.Error("two searches at once"); return nil })
	asked <- nil
	link(func(l *Link) bool { return l.Discovery == "done" })
	points, err := LoadPoints(t.Context(), db, id)
	if err != nil || len(points) != 2 {
		t.Fatalf("%d points (%v)", len(points), err)
	}
	if p := points[0]; p.Address != "1/2001" || p.Value != 0 || p.Quality != models.QualityBad || p.Flags != "NaN" {
		t.Errorf("a value that is no number is %+v", p)
	}
	m.Discover(func(context.Context) error { return errors.New("the station is off") })
	link(func(l *Link) bool { return l.Discovery == "error" && l.DiscoveryEr == "the station is off" })
	// What a station that does not finish in time has sent is saved all the same.
	for m.asking.Load() { // the search before it is saved, and about to end
		time.Sleep(time.Millisecond)
	}
	m.limit = 10 * time.Millisecond
	m.Saw(&Point{Address: "1/3001", Kind: "it", Value: 7, SeenAt: now}, false)
	m.Discover(func(ctx context.Context) error { <-ctx.Done(); return errors.New("it did not finish") })
	link(func(l *Link) bool { return l.Discovery == "error" && l.DiscoveryEr == "it did not finish" })
	if points, err = LoadPoints(t.Context(), db, id); err != nil || len(points) != 3 {
		t.Errorf("%d points of a search that did not end (%v)", len(points), err)
	}

	tag := models.NewTag(id, "1/5001:sc", "Pump", "BOOL")
	m.Command("iec104", &tag, true, "executed", nil)
	m.Command("iec104", &tag, false, "", errors.New("refused"))
	var results string
	if err := db.QueryRowContext(t.Context(), `SELECT string_agg(username || ' ' || action || ' ' || (details->>'result') || ' ' || success, ', ' ORDER BY id) FROM audit_logs`).
		Scan(&results); err != nil || results != fmt.Sprintf("driver-iec104:%d iec104.command executed true, driver-iec104:%[1]d iec104.command refused false", id) {
		t.Errorf("the audit log has %q (%v)", results, err)
	}

	cancel()
	<-kept
	if l := link(func(l *Link) bool { return !l.Connected }); l.Info != "" || l.Events != 2 {
		t.Errorf("after the end the link is %+v", l)
	}
}

func TestStamps(t *testing.T) {
	var s Stamps
	now := time.Now()
	source := now.Add(-time.Second).Truncate(time.Millisecond)
	for i := range int64(3) { // three changes in one millisecond stay three
		if at, us := s.Of(source, now); !at.Equal(source) || us != source.UnixMicro()+i {
			t.Errorf("event %d is at %s, %d", i, at, us)
		}
	}
	for _, wrong := range []time.Time{{}, now.Add(time.Hour), now.Add(-400 * 24 * time.Hour)} {
		if at, us := s.Of(wrong, now); us != 0 || at.Before(now) || at.Sub(now) > 10*time.Millisecond {
			t.Errorf("the time %s gives %s, %d", wrong, at, us)
		}
	}
	a, _ := s.Of(time.Time{}, now)
	if b, _ := s.Of(time.Time{}, now); b.Sub(a) != time.Millisecond {
		t.Errorf("two events without a time are %s apart", b.Sub(a))
	}
}
