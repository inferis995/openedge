package handlers

import (
	"context"
	"encoding/csv"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

// compute works out the history of organization 1 in the days of [from, to].
func (f *oeeFixture) compute(from, to time.Time) {
	f.T.Helper()
	if _, err := f.h.recompute(context.Background(), 1, from, to, time.Now()); err != nil {
		f.T.Fatal(err)
	}
}

// history asks for the rows of a kind.
func (f *oeeFixture) history(size, query string) []HistoryRow {
	f.T.Helper()
	var a oeeHistoryAnswer
	f.ok(anna, http.MethodGet, "/api/oee/history-v2?bucket="+size+"&"+query, nil, &a)
	if a.TZ != "Europe/Rome" {
		f.T.Errorf("times on the clock of %q", a.TZ)
	}
	return a.Rows
}

// A night shift is one, of the day it began, over midnight and over the
// change of the clocks: nine hours in October, seven in March.
func TestANightShiftIsOne(t *testing.T) {
	f := newOEE(t)
	f.shift("Notte", "22:00", "06:00", "{2,6}") // Tuesdays and Saturdays
	line := f.profile("Linea A", runTag, 0, 0, 0)
	for _, night := range []struct {
		evening, morning string
		hours            float64
	}{{"2025-10-25", "2025-10-26", 9}, {"2026-03-28", "2026-03-29", 7}, {"2026-03-03", "2026-03-04", 8}} {
		// On since the afternoon, off for the last hour of the night.
		f.runs(runTag, rome(t, night.evening+" 15:00"), rome(t, night.morning+" 05:00"))
		f.compute(rome(t, night.evening+" 12:00"), rome(t, night.morning+" 12:00"))
		query := "profile_id=" + itoa(line) + "&from=" + night.evening + "&to=" + night.morning + "T12:00"
		var a oeeHistoryAnswer
		f.ok(anna, http.MethodGet, "/api/oee/by-shift?"+query, nil, &a)
		if len(a.Rows) != 1 {
			t.Fatalf("%s: %d rows for one night: %+v", night.evening, len(a.Rows), a.Rows)
		}
		r := a.Rows[0]
		if r.Date != night.evening || r.ShiftName != "Notte" || r.PlannedMin != night.hours*60 || r.RunMin != night.hours*60-60 {
			t.Errorf("%s: %s of %s, planned %v, run %v", night.evening, r.ShiftName, r.Date, r.PlannedMin, r.RunMin)
		}
		near(t, "availability", r.Availability, 100*(night.hours-1)/night.hours)
		if at := r.BucketStart.Format("2006-01-02 15:04"); at != night.evening+" 22:00" {
			t.Errorf("begins at %s", at)
		}

		// Its hours, each with the shift it is of: two of the evening, the
		// others of the day after.
		hours := f.history(bucketHour, query)
		if len(hours) != int(night.hours) || hours[1].Date != night.evening || hours[2].Date != night.morning {
			t.Errorf("%s: %d hours", night.evening, len(hours))
		}
		for _, h := range hours {
			if h.ShiftName != "Notte" || h.PlannedMin != 60 {
				t.Errorf("%s: %q, planned %v", h.BucketStart, h.ShiftName, h.PlannedMin)
			}
		}
		// The two calendar days have a part of it each.
		days := f.history(bucketDay, query)
		if len(days) != 2 || days[0].PlannedMin != 120 || days[1].PlannedMin != night.hours*60-120 {
			t.Errorf("%s: days %+v", night.evening, days)
		}
		f.Exec(`DELETE FROM tag_history`)
	}
}

// Readings that arrive hours late change the hours, the shift and the day
// they are of at the next pass of the job.
func TestLateReadingsChangeTheHistory(t *testing.T) {
	f := newOEE(t)
	loc, _ := time.LoadLocation("Europe/Rome")
	now := time.Now().In(loc)
	at := func(h int) time.Time { return time.Date(now.Year(), now.Month(), now.Day()-1, h, 0, 0, 0, loc) } // yesterday
	f.shift("Mattina", "06:00", "14:00", "{0,1,2,3,4,5,6}")
	line := f.profile("Linea A", runTag, producedTag, goodTag, 100)
	f.Put(runTag, at(5), 1)
	f.Put(goodTag, at(6), 0)
	f.Put(goodTag, at(13).Add(30*time.Minute), 450)
	f.Put(producedTag, at(6), 0)
	f.Put(producedTag, at(7), 100)
	f.Bad(runTag, at(9)) // the gateway goes away
	f.Bad(producedTag, at(9))

	if err := f.h.KeepHistory(context.Background(), at(14).Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	shift := func() HistoryRow {
		t.Helper()
		var a oeeHistoryAnswer
		f.ok(anna, http.MethodGet, "/api/oee/by-shift?profile_id="+itoa(line)+"&from=yesterday&to=today", nil, &a)
		if len(a.Rows) != 1 {
			t.Fatalf("%d shifts", len(a.Rows))
		}
		return a.Rows[0]
	}
	s := shift()
	near(t, "coverage before", s.Coverage, 100*3.0/8)
	near(t, "availability before", s.Availability, 100)

	// Three hours later it sends what it kept: off from 11 to 13, 500 pieces.
	f.Exec(`DELETE FROM tag_history WHERE quality = 2`)
	f.Put(runTag, at(11), 0)
	f.Put(runTag, at(13), 1)
	f.Put(producedTag, at(13).Add(30*time.Minute), 500)
	if err := f.h.KeepHistory(context.Background(), at(17).Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	s = shift()
	near(t, "coverage", s.Coverage, 100)
	near(t, "availability", s.Availability, 75)
	near(t, "pieces", s.PiecesProduced, 500)
	near(t, "performance", s.Performance, 100*5.0/6)
	near(t, "quality", s.Quality, 90)
	near(t, "pieces checked", s.PiecesChecked, 500)
	hours := f.history(bucketHour, "profile_id="+itoa(line)+"&from=yesterday&to=today")
	if len(hours) != 8 || hours[5].RunMin != 0 || hours[6].RunMin != 0 || hours[7].RunMin != 60 {
		t.Errorf("%d hours: %+v", len(hours), hours)
	}
	// The same again: the same rows.
	var before, after int
	f.count(&before)
	if err := f.h.KeepHistory(context.Background(), at(17).Add(65*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if f.count(&after); before != after || before == 0 {
		t.Errorf("%d rows, then %d", before, after)
	}
}

func (f *oeeFixture) count(n *int) {
	f.T.Helper()
	if err := f.QueryRowContext(context.Background(), `SELECT count(*) FROM oee_history`).Scan(n); err != nil {
		f.T.Fatal(err)
	}
}

// The job begins again from the night shift that was on 48 hours ago, and
// after a stop from the last hour there is.
func TestSinceWhenTheHistoryIsComputed(t *testing.T) {
	f := newOEE(t)
	from := func(now string) string {
		t.Helper()
		got, err := f.h.historyFrom(context.Background(), 1, rome(t, now))
		if err != nil {
			t.Fatal(err)
		}
		return got.In(rome(t, now).Location()).Format("2006-01-02 15:04")
	}
	if got := from("2026-03-10 04:30"); got != "2026-03-03 04:30" {
		t.Errorf("the first time from %s", got)
	}
	f.Exec(`INSERT INTO oee_history (org_id, bucket_start, bucket_size) VALUES (1, $1, 'hour'), (2, now(), 'hour')`, rome(t, "2026-03-10 03:00"))
	if got := from("2026-03-10 04:30"); got != "2026-03-08 04:30" {
		t.Errorf("from %s", got)
	}
	f.shift("Notte", "22:00", "06:00", "{0,1,2,3,4,5,6}")
	if got := from("2026-03-10 04:30"); got != "2026-03-07 22:00" {
		t.Errorf("in the middle of a night shift from %s", got)
	}
	if got := from("2026-03-20 12:00"); got != "2026-03-09 22:00" {
		t.Errorf("after ten days from %s", got)
	}
	if got := from("2026-06-01 12:00"); got != "2026-05-01 12:00" {
		t.Errorf("after months from %s", got)
	}
}

// What the historian no longer keeps does not take the history with it.
func TestTheHistoryOutlivesTheReadings(t *testing.T) {
	f := newOEE(t)
	line := f.profile("Linea A", runTag, 0, 0, 0)
	f.runs(runTag, rome(t, "2026-03-02 09:00"), rome(t, "2026-03-03 12:00"))
	f.compute(rome(t, "2026-03-03 00:00"), rome(t, "2026-03-03 23:00"))
	query := "profile_id=" + itoa(line) + "&from=2026-03-03&to=2026-03-04"
	f.Exec(`DELETE FROM tag_history`)
	f.compute(rome(t, "2026-03-03 00:00"), rome(t, "2026-03-03 23:00"))
	days := f.history(bucketDay, query)
	if len(days) != 1 || days[0].RunMin != 720 {
		t.Fatalf("%+v", days)
	}
	if hours := f.history(bucketHour, query); len(hours) != 24 || hours[11].RunMin != 60 || hours[12].RunMin != 0 {
		t.Errorf("%d hours", len(hours))
	}
	// A day that turns out not to have been planned has no rows any more.
	f.Exec(`INSERT INTO maintenance_windows (title, start_at, end_at, org_id) VALUES ('Fermo impianto', $1, $2, 1)`,
		rome(t, "2026-03-03 00:00"), rome(t, "2026-03-04 00:00"))
	f.compute(rome(t, "2026-03-03 00:00"), rome(t, "2026-03-03 23:00"))
	if days := f.history(bucketDay, query); len(days) != 0 {
		t.Errorf("%+v", days)
	}
}

// All the lines together are their minutes and their pieces together, in the
// days, in the shifts and in the last seven days alike.
func TestAllTheLinesTogether(t *testing.T) {
	f := newOEE(t)
	loc, _ := time.LoadLocation("Europe/Rome")
	now := time.Now().In(loc)
	at := func(h int) time.Time { return time.Date(now.Year(), now.Month(), now.Day()-2, h, 0, 0, 0, loc) }
	f.shift("Mattina", "06:00", "14:00", "{0,1,2,3,4,5,6}")
	f.profile("Linea A", runTag, 0, 0, 0)
	f.profile("Linea B", 1, 0, 0, 0)
	f.runs(runTag, at(5), at(8)) // 2 of its 8 hours
	f.runs(1, at(5))             // 6 of the 6 it is known for
	f.Bad(1, at(12))
	f.compute(at(0), at(23))
	want := 100 * 8.0 / 14
	query := "from=" + at(0).Format(time.DateOnly) + "&to=yesterday"
	for _, size := range []string{bucketDay, bucketShift} {
		rows := f.history(size, query)
		if len(rows) != 1 || rows[0].ProfileID != nil {
			t.Fatalf("%s: %+v", size, rows)
		}
		near(t, size, rows[0].OEE, want)
		near(t, size+" coverage", rows[0].Coverage, 100*14.0/16)
	}
	var trend []OEEHistoryPoint
	f.ok(anna, http.MethodGet, "/api/oee/history", nil, &trend)
	if len(trend) != trendDays || trend[trendDays-3].Date != at(0).Format(time.DateOnly) {
		t.Fatalf("%+v", trend)
	}
	near(t, "the trend", trend[trendDays-3].OEE, want)
	if d := trend[trendDays-4]; d.OEE != nil || d.Unplanned {
		t.Errorf("a day nothing is known of: %+v", d)
	}
	// The other organization has none of it.
	var a oeeHistoryAnswer
	f.ok(rival, http.MethodGet, "/api/oee/by-shift?"+query, nil, &a)
	if len(a.Rows) != 0 {
		t.Errorf("%+v", a.Rows)
	}
	if w := f.do(rival, http.MethodGet, "/api/oee/by-shift?profile_id=1&"+query, nil); w.Code != http.StatusNotFound {
		t.Errorf("another organization's profile: %d", w.Code)
	}
}

func TestRecomputeOnDemand(t *testing.T) {
	f := newOEE(t)
	line := f.profile("Linea A", runTag, 0, 0, 0)
	f.runs(runTag, rome(t, "2026-03-02 09:00"), rome(t, "2026-03-03 12:00"))
	var done struct {
		TZ   string
		Rows int
	}
	f.ok(boss, http.MethodPost, "/api/oee/recompute", map[string]string{"from": "2026-03-03", "to": "2026-03-03 18:00"}, &done)
	if done.Rows != 50 || done.TZ != "Europe/Rome" { // a day and its hours, of the line and of all of them
		t.Errorf("%+v", done)
	}
	if days := f.history(bucketDay, "profile_id="+itoa(line)+"&from=2026-03-03&to=2026-03-04"); len(days) != 1 || days[0].RunMin != 720 {
		t.Errorf("%+v", days)
	}
	for _, body := range []map[string]string{{}, {"from": "ieri"}, {"from": "2026-03-03", "to": "2026-03-01"}, {"from": "2026-01-01", "to": "2026-03-01"}} {
		if w := f.do(boss, http.MethodPost, "/api/oee/recompute", body); w.Code != http.StatusBadRequest {
			t.Errorf("%v: %d", body, w.Code)
		}
	}
	for _, q := range []string{"from=ieri", "from=2026-03-03&to=2026-03-03", "bucket=week"} {
		if w := f.do(boss, http.MethodGet, "/api/oee/history-v2?"+q, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}

// csvRows reads a file: its headings, and its rows by heading.
func (f *oeeFixture) csvRows(path string) []map[string]string {
	f.T.Helper()
	w := f.do(anna, http.MethodGet, path, nil)
	if w.Code != http.StatusOK {
		f.T.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	all, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil {
		f.T.Fatal(err)
	}
	var out []map[string]string
	for _, cells := range all[1:] {
		row := map[string]string{}
		for i, c := range cells {
			if name := all[0][i]; name == "UTC" || name == "UTC offset" {
				row[all[0][i-1]] += " " + c
			} else {
				row[name] = c
			}
		}
		out = append(out, row)
	}
	return out
}

// The files are on the plant's clock and say so, night shifts whole, with
// empty cells for what is not known.
func TestTheFilesAreOnThePlantsClock(t *testing.T) {
	f := newOEE(t)
	f.shift("Notte", "22:00", "06:00", "{0,1,2,3,4,5,6}")
	line := f.profile("=Linea A", runTag, 0, 0, 0)
	f.runs(runTag, rome(t, "2026-03-03 15:00"), rome(t, "2026-03-04 04:00"))
	f.compute(rome(t, "2026-03-03 00:00"), rome(t, "2026-03-04 12:00"))
	query := "from=2026-03-03T12:00&to=2026-03-04T12:00&profile_id=" + itoa(line)

	rows := f.csvRows("/api/oee/export/by-shift.csv?" + query)
	if len(rows) != 1 {
		t.Fatalf("%v", rows)
	}
	want := map[string]string{"Linea": "'=Linea A", "Data": "2026-03-03", "Turno": "Notte", "Inizio (Europe/Rome)": "2026-03-03 22:00 +01:00",
		"Fine (Europe/Rome)": "2026-03-04 06:00 +01:00", "OEE %": "75.0", "Prestazioni %": "", "Minuti pianificati": "480.0", "Minuti in marcia": "360.0", "Pezzi prodotti": ""}
	for k, v := range want {
		if rows[0][k] != v {
			t.Errorf("%s: %q, want %q", k, rows[0][k], v)
		}
	}
	rows = f.csvRows("/api/oee/export/history.csv?lang=en&" + query)
	if len(rows) != 8 || rows[0]["Start (Europe/Rome)"] != "2026-03-03 22:00 +01:00" || rows[7]["Running minutes"] != "0.0" {
		t.Errorf("%v", rows)
	}
	// Without a profile: the line, and all of them together.
	rows = f.csvRows("/api/oee/export/history.csv?bucket=day&from=2026-03-03&to=2026-03-04")
	if len(rows) != 2 || rows[0]["Linea"] != "Tutte le linee" || rows[0]["Periodo"] != "giorno" {
		t.Errorf("%v", rows)
	}
	if rows = f.csvRows("/api/oee/export/profiles.csv"); len(rows) != 1 || rows[0]["Tag di marcia"] != itoa(runTag) || rows[0]["Segue i turni"] != "sì" ||
		rows[0]["Senza tag di marcia, fermi da"] != "valori insoliti" {
		t.Errorf("%v", rows)
	}

	f.Exec(`INSERT INTO oee_loss_events (profile_id, category_id, start_at, end_at, source, notes) VALUES ($1, 1, $2, $3, 'alarm', '@cmd')`,
		line, rome(t, "2026-03-03 23:30"), rome(t, "2026-03-04 00:15"))
	rows = f.csvRows("/api/oee/export/losses.csv?" + query)
	if len(rows) != 1 || rows[0]["Inizio (Europe/Rome)"] != "2026-03-03 23:30 +01:00" || rows[0]["Durata (min)"] != "45.0" || rows[0]["Note"] != "'@cmd" || rows[0]["Origine"] != "allarme" {
		t.Errorf("%v", rows)
	}
}

// A minute is lost once: alarms open together are one stop, a stop outside
// the planned time is none, and what a breakdown took a setup does not.
func TestAMinuteIsLostOnce(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	f.shift("Mattina", "06:00", "14:00", "{0,1,2,3,4,5,6}")
	line := f.profile("Linea A", runTag, 0, 0, 0)
	other := f.profile("Senza tag", 0, 0, 0, 0)
	f.runs(runTag, day("00:00"), day("08:00"), day("09:30"))
	f.Exec(`INSERT INTO alarm_events (tag_id, severity, message, trigger_time, clear_time) VALUES
		(1, 'critical', 'a', $1, $2), (4, 'CRITICAL', 'b', $3, $4), (1, 'critical', 'night', $5, $6), (1, 'warning', 'c', $1, $2), (6, 'critical', 'rival', $1, $2)`,
		day("08:00"), day("09:00"), day("08:30"), day("09:30"), day("05:00"), day("05:30"))
	f.Exec(`INSERT INTO maintenance_windows (title, start_at, end_at, org_id) VALUES ('Cambio formato', $1, $2, 1)`, day("09:00"), day("10:00"))
	for range 2 { // the job runs every hour
		if err := PopulateLossEvents(context.Background(), f.DB.DB, day("13:00")); err != nil {
			t.Fatal(err)
		}
	}
	f.compute(day("00:00"), day("23:00"))
	period := "&from=2026-03-03&to=2026-03-04"
	var tree struct {
		Categories   []LossCategoryAgg
		TotalMinutes float64 `json:"total_minutes"`
		TZ           string
	}
	f.ok(anna, http.MethodGet, "/api/oee/loss-tree?profile_id="+itoa(line)+period, nil, &tree)
	if tree.TotalMinutes != 120 || len(tree.Categories) != 3 || tree.TZ != "Europe/Rome" {
		t.Fatalf("%+v", tree)
	}
	if c := tree.Categories[0]; c.Code != "breakdown" || c.TotalMinutes != 90 || c.EventsCount != 1 || c.PercentOfTotal != 75 {
		t.Errorf("%+v", c)
	}
	if c := tree.Categories[1]; c.Code != "setup" || c.TotalMinutes != 30 || c.EventsCount != 1 {
		t.Errorf("%+v", c)
	}
	var rel ReliabilityStats
	f.ok(anna, http.MethodGet, "/api/oee/profiles/"+itoa(line)+"/reliability?"+period[1:], nil, &rel)
	if rel.BreakdownCount != 1 || rel.TotalRepairMin != 90 {
		t.Errorf("%+v", rel)
	}
	near(t, "running", rel.TotalRunMin, 390)
	near(t, "between failures", rel.MTBFMinutes, 390)
	near(t, "to repair", rel.MTTRMinutes, 90)
	f.ok(anna, http.MethodGet, "/api/oee/loss-tree?profile_id="+itoa(other)+period, nil, &tree)
	if tree.TotalMinutes != 60 { // the changeover only: it has no gateway
		t.Errorf("a line without tags lost %v minutes", tree.TotalMinutes)
	}
	if w := f.do(rival, http.MethodGet, "/api/oee/loss-tree?profile_id="+itoa(line)+period, nil); w.Code != http.StatusNotFound {
		t.Errorf("another organization's profile: %d", w.Code)
	}
}

func TestLossesInsideThePlannedTime(t *testing.T) {
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	ev := func(code, from, to string) lossEvent {
		return lossEvent{Span: intervals.Span{From: day(from), To: day(to)}, code: code}
	}
	planned := []stretch{{Window: history.Window{From: day("06:00"), To: day("10:00")}}, {Window: history.Window{From: day("10:30"), To: day("14:00")}}}
	got := addLosses([]lossEvent{ev("setup", "09:45", "10:45"), ev("minor_stop", "09:50", "09:55"), ev("breakdown", "10:40", "11:00"), ev("breakdown", "15:00", "16:00")}, planned)
	want := map[string]lost{"breakdown": {1, 20}, "minor_stop": {1, 5}, "setup": {1, 20}}
	for code, w := range want {
		if got[code] != w {
			t.Errorf("%s: %+v, want %+v", code, got[code], w)
		}
	}
}

// A rule is violated when all of its hours are, decided by nothing when one
// is not known or the last one is old.
func TestAnAlertRuleJudgesKnownHours(t *testing.T) {
	f := newOEE(t)
	day := func(s string) time.Time { return rome(t, "2026-03-03 "+s) }
	line := f.profile("Linea A", runTag, 0, 0, 0)
	put := func(at string, profile, org any, v any) {
		f.Exec(`INSERT INTO oee_history (profile_id, org_id, bucket_start, bucket_end, bucket_size, oee) VALUES ($1, $2, $3, $4, 'hour', $5)`,
			profile, org, day(at), day(at).Add(time.Hour), v)
	}
	put("08:00", line, 1, 90)
	put("09:00", line, 1, 60)
	put("10:00", line, 1, 50)
	put("10:00", nil, 1, 95)
	put("10:00", nil, 2, 10)
	judge := func(profile *int, minutes int, now string) (bool, float64, bool) {
		t.Helper()
		r := alertRuleNow{profileID: profile, orgID: intRef(1), metric: "oee", op: "<", threshold: 70, sustainedMin: minutes}
		violated, last, ok, err := r.judge(context.Background(), f.DB.DB, day(now))
		if err != nil {
			t.Fatal(err)
		}
		return violated, last, ok
	}
	for _, c := range []struct {
		what         string
		profile      *int
		minutes      int
		now          string
		violated, ok bool
	}{
		{"two hours below", &line, 120, "11:05", true, true},
		{"not three", &line, 180, "11:05", false, true},
		{"not enough hours yet", &line, 300, "11:05", false, true},
		{"all the lines, of this organization", nil, 60, "11:05", false, true},
		{"an hour of long ago", &line, 60, "18:00", false, false},
	} {
		if violated, _, ok := judge(c.profile, c.minutes, c.now); violated && ok != c.violated || ok != c.ok {
			t.Errorf("%s: violated %v, known %v", c.what, violated, ok)
		}
	}
	if _, last, _ := judge(&line, 60, "11:05"); last != 50 {
		t.Errorf("the last hour: %v", last)
	}
	put("11:00", line, 1, nil)
	if _, _, ok := judge(&line, 120, "12:05"); ok {
		t.Error("an hour nothing is known of was judged")
	}

	// Violated, notified, violated again within two hours, then normal.
	f.Exec(`DELETE FROM oee_history WHERE bucket_start = $1`, day("11:00"))
	f.Exec(`INSERT INTO oee_alert_rules (org_id, profile_id, name, metric, op, threshold, sustained_minutes, severity) VALUES (1, $1, 'bassa', 'oee', '<', 70, 60, 'warning')`, line)
	d := &notifications.Dispatcher{}
	state := func(now string) (state string, at *time.Time) {
		t.Helper()
		if err := EvaluateAlertRules(context.Background(), f.DB.DB, d, day(now)); err != nil {
			t.Fatal(err)
		}
		if err := f.QueryRowContext(context.Background(), `SELECT last_state, last_notified_at FROM oee_alert_rules`).Scan(&state, &at); err != nil {
			t.Fatal(err)
		}
		return state, at
	}
	if s, at := state("11:05"); s != "violating" || at == nil || !at.Equal(day("11:05")) {
		t.Errorf("%s at %v", s, at)
	}
	if _, at := state("11:10"); !at.Equal(day("11:05")) {
		t.Errorf("notified again at %v", at)
	}
	put("11:00", line, 1, 88)
	if s, _ := state("12:05"); s != "normal" {
		t.Errorf("then %s", s)
	}
}

// The tree adds up minutes, not percentages, at every level.
func TestTheHierarchyAddsUp(t *testing.T) {
	measured := func(planned, run float64) oeeMeasure {
		return oeeMeasure{Planned: planned, Known: planned, Run: run, Availability: sourceTag, Performance: sourceNone, Quality: sourceNone}
	}
	now := &linesNow{
		profiles: []OEEProfile{{ID: 1, Name: "A", AreaID: intRef(10), TargetOEE: 80, WindowMinutes: 480}, {ID: 2, Name: "B", AreaID: intRef(10), TargetOEE: 60, WindowMinutes: 480},
			{ID: 3, Name: "C", AreaID: intRef(11), TargetOEE: 44, WindowMinutes: 480}, {ID: 4, Name: "D"}},
		measures: []oeeMeasure{measured(480, 480), measured(120, 0), measured(200, 100), measured(60, 30)},
	}
	sites, loose := oeeTree(now, map[int]areaPlace{10: {name: "Imbottigliamento", site: "Napoli", siteID: 5}, 11: {name: "Etichette", site: "Napoli", siteID: 5}})
	if len(sites) != 1 || len(sites[0].Children) != 2 || loose == nil || len(loose.Children) != 1 {
		t.Fatalf("%+v %+v", sites, loose)
	}
	near(t, "area", sites[0].Children[0].Snapshot.OEE, 80)
	near(t, "site", sites[0].Snapshot.OEE, 100*580/800.0)
	near(t, "no area", loose.Snapshot.OEE, 50)
	near(t, "the area's target", sites[0].Children[0].Snapshot.Target, 76)
	near(t, "the site's target", sites[0].Snapshot.Target, 68)
	if w := sites[0].Snapshot.WindowMinutes; w != 480 || loose.Snapshot.Target != nil {
		t.Errorf("window %d, no target %v", w, loose.Snapshot.Target)
	}
}

func TestTheProfilesTag(t *testing.T) {
	f := newOEE(t)
	now := time.Now()
	f.Put(runTag, now.AddDate(0, 0, -10), 1)
	f.Put(runTag, now.Add(-42*time.Hour), 0)
	f.Put(producedTag, now.Add(-30*time.Hour), 90)
	f.Put(producedTag, now.Add(-20*time.Hour), 100)
	f.Put(producedTag, now.Add(-10*time.Hour), 5)
	var r struct {
		OK           bool
		Warnings     []string
		SamplesCount int64    `json:"samples_count"`
		RunPercent   *float64 `json:"run_percent"`
		Increase     *float64
		CurrentValue *float64 `json:"current_value"`
	}
	f.ok(boss, http.MethodGet, "/api/oee/test-tag/3?role=running", nil, &r)
	if !r.OK || r.RunPercent == nil || *r.RunPercent < 74.9 || *r.RunPercent > 75.1 || len(r.Warnings) != 0 {
		t.Errorf("run tag: %+v", r)
	}
	f.ok(boss, http.MethodGet, "/api/oee/test-tag/4?role=counter", nil, &r)
	near(t, "counted", r.Increase, 15)
	if !r.OK || r.SamplesCount != 3 {
		t.Errorf("counter: %+v", r)
	}
	f.ok(boss, http.MethodGet, "/api/oee/test-tag/2?role=counter", nil, &r)
	if r.OK || !slices.Equal(r.Warnings, []string{"no_data"}) || r.CurrentValue != nil {
		t.Errorf("silent tag: %+v", r)
	}
	if w := f.do(boss, http.MethodGet, "/api/oee/test-tag/6", nil); w.Code != http.StatusNotFound {
		t.Errorf("another organization's tag: %d", w.Code)
	}
}

// The overview has a figure for each line and one for all of them; an
// organization without lines has the platform's settings only when they are
// its own.
func TestTheOverview(t *testing.T) {
	f := newOEE(t)
	now := time.Now()
	f.Exec(`INSERT INTO global_settings (key, value) VALUES ('oee_run_time_tag', '3'), ('oee_window_minutes', '120'), ('oee_target', '80')`)
	f.runs(runTag, now.Add(-10*time.Hour), now.Add(-time.Hour))
	var ov OEEOverview
	f.ok(anna, http.MethodGet, "/api/oee", nil, &ov)
	if ov.Mode != "legacy" || ov.Legacy != nil {
		t.Errorf("two organizations, and the settings are shown to one: %+v", ov)
	}
	f.ok(global, http.MethodGet, "/api/oee", nil, &ov)
	if ov.Legacy == nil || ov.Legacy.WindowMinutes != 120 || ov.Legacy.AvailabilitySource != sourceTag {
		t.Fatalf("the administrator's: %+v", ov.Legacy)
	}
	if a := ov.Legacy.Availability; a == nil || *a < 49.9 || *a > 50.1 || *ov.Legacy.Target != 80 {
		t.Errorf("availability %v", a)
	}
	f.Exec(`UPDATE global_settings SET value = '0' WHERE key = 'oee_run_time_tag'`)
	f.ok(global, http.MethodGet, "/api/oee", nil, &ov)
	if ov.Legacy != nil {
		t.Errorf("no tag was chosen: %+v", ov.Legacy)
	}
}

func TestTheOverviewOfTheLines(t *testing.T) {
	f := newOEE(t)
	now := time.Now()
	f.runs(runTag, now.Add(-10*time.Hour), now.Add(-time.Hour))
	var ov OEEOverview
	var p OEEProfile
	body := map[string]any{"name": "Linea A", "area_id": 1, "run_time_tag_id": runTag, "run_from": 1, "run_to": 1, "window_minutes": 60, "target_oee": 75}
	f.ok(boss, http.MethodPost, "/api/oee/profiles", body, &p)
	if p.RunFrom == nil || *p.RunFrom != 1 || !p.RespectShifts || p.AvailabilityMode != sourceValues {
		t.Errorf("%+v", p)
	}
	f.ok(anna, http.MethodGet, "/api/oee", nil, &ov)
	if ov.Mode != "profiles" || len(ov.Profiles) != 1 || ov.Rollup == nil {
		t.Fatalf("%+v", ov)
	}
	line := ov.Profiles[0].Snapshot
	near(t, "the line", line.Coverage, 100)
	if line.Availability == nil || *line.Availability > 0.1 || *line.Target != 75 || line.WindowMinutes != 60 {
		t.Errorf("stopped for an hour: %+v", line)
	}
	body["run_from"], body["run_to"] = 2, 1
	if w := f.do(boss, http.MethodPut, "/api/oee/profiles/"+itoa(p.ID), body); w.Code != http.StatusBadRequest {
		t.Errorf("a range upside down: %d", w.Code)
	}
	body["run_from"], body["run_time_tag_id"] = 0, 6
	if w := f.do(boss, http.MethodPut, "/api/oee/profiles/"+itoa(p.ID), body); w.Code != http.StatusBadRequest {
		t.Errorf("another organization's tag: %d", w.Code)
	}
	if w := f.do(rival, http.MethodDelete, "/api/oee/profiles/"+itoa(p.ID), nil); w.Code != http.StatusNotFound {
		t.Errorf("deleted by another organization: %d", w.Code)
	}
	if w := f.do(boss, http.MethodDelete, "/api/oee/profiles/"+itoa(p.ID), nil); w.Code != http.StatusNoContent {
		t.Errorf("deleting: %d", w.Code)
	}
}
