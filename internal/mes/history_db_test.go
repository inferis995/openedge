package mes

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

func put(t *testing.T, conn *sql.DB, tag int, at time.Time, v float64) {
	t.Helper()
	_, err := conn.ExecContext(context.Background(), `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`, at, tag, v)
	must(t, err)
}

// lost stores the row an outage leaves.
func lost(t *testing.T, conn *sql.DB, tag int, at time.Time) {
	t.Helper()
	_, err := conn.ExecContext(context.Background(), `INSERT INTO tag_history (time, tag_id, quality) VALUES ($1, $2, 2)`, at, tag)
	must(t, err)
}

func shownFigure(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(math.Round(*v*1000) / 1000)
}

// An order that ran from 10:00 to 12:00.
func TestProcessValuesOfAnOrder(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	for _, q := range []string{
		`UPDATE tags SET data_type = 'STRING' WHERE id = 2`,
		`UPDATE tags SET data_type = 'BOOL' WHERE id = 3`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'vuoto')`,
		`INSERT INTO asset_tags VALUES (1, 6), (1, 6)`,
	} {
		_, err := conn.ExecContext(ctx, q)
		must(t, err)
	}
	// The setpoint nobody touched since the day before.
	put(t, conn, 4, at(-16, 0), 75)
	// On since the day before, off from 10:30 to 11:00.
	put(t, conn, 3, at(-2, 0), 1)
	put(t, conn, 3, at(10, 30), 0)
	put(t, conn, 3, at(11, 0), 1)
	// Without communication from 10:30 to 11:30.
	put(t, conn, 1, at(9, 0), 90)
	lost(t, conn, 1, at(10, 30))
	put(t, conn, 1, at(11, 30), 94)
	put(t, conn, 1, at(12, 0), 94)
	put(t, conn, 1, at(13, 0), 500) // after the order
	// Never a value, and a text.
	lost(t, conn, 6, at(10, 30))
	_, err := conn.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 2, 'BLU')`, at(11, 0))
	must(t, err)

	now := at(8, 0)
	st.Now = func() time.Time { return now }
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("PV-1"), Item: strp("ART"), Quantity: floatp(10), AssetID: intp(1)}, "tester", "", 0, "")
	must(t, err)
	now = at(10, 0)
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionStart, "op", "")
	must(t, err)
	first, err := st.Summary(ctx, 1, o.ID)
	must(t, err)
	if len(first.ProcessValues) > 0 && first.ProcessValues[0].Samples != 0 {
		t.Errorf("an order started this instant has samples: %+v", first.ProcessValues[0])
	}
	now = at(12, 0)
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionComplete, "op", "")
	must(t, err)
	now = at(20, 0)
	sum, err := st.Summary(ctx, 1, o.ID)
	must(t, err)

	want := map[string]string{ // samples min avg max coverage
		"diametro": "0 75 75 75 1",
		"marcia":   "2 0 0.75 1 1",
		"pezzi":    "1 90 92 94 0.5",
		"scarti":   "1 - - - 0.5",
		"vuoto":    "0 - - - 0",
	}
	if len(sum.ProcessValues) != len(want) {
		t.Errorf("%d process values, want %d", len(sum.ProcessValues), len(want))
	}
	for _, p := range sum.ProcessValues {
		got := fmt.Sprint(p.Samples, " ", shownFigure(p.Min), " ", shownFigure(p.Avg), " ", shownFigure(p.Max), " ", p.Coverage)
		if got != want[p.Alias] {
			t.Errorf("%s: %s, want %s", p.Alias, got, want[p.Alias])
		}
	}
}

// A machine that only ever lost its communication exchanged nothing.
func TestInterconnectionIsProvedByGoodReadings(t *testing.T) {
	_, conn := testStore(t)
	ctx := context.Background()
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	_, err := conn.ExecContext(ctx, `INSERT INTO tags (gateway_id, alias) VALUES (1, 'spenta')`)
	must(t, err)
	_, err = conn.ExecContext(ctx, `INSERT INTO asset_tags VALUES (2, 6)`)
	must(t, err)
	lost(t, conn, 1, from.Add(time.Hour))
	put(t, conn, 1, from.Add(2*time.Hour), 5)
	put(t, conn, 1, from.Add(3*time.Hour), 6)
	lost(t, conn, 1, from.Add(4*time.Hour))
	lost(t, conn, 6, from.Add(time.Hour))

	var b reports.Block
	doc := docOf(&reports.SectionEnv{From: from, To: from.AddDate(0, 1, 0), Language: "en"})
	must(t, interconnectionBlock(ctx, conn, 1, &sectionParams{}, doc, &b))
	want := map[string]string{ // connected, first, last, values
		"Pressa 1": "yes 01/03/2026 02:00 01/03/2026 03:00 2",
		"Pressa 2": "no — — 0",
	}
	for _, row := range b.Tables[0].Rows {
		got := fmt.Sprint(row[4].Text, " ", row[5].Text, " ", row[6].Text, " ", row[7].Text)
		if got != want[row[0].Text] {
			t.Errorf("%s: %s, want %s", row[0].Text, got, want[row[0].Text])
		}
	}
	if len(b.Tables[0].Rows) != 2 {
		t.Errorf("%d machines, want 2", len(b.Tables[0].Rows))
	}
}
