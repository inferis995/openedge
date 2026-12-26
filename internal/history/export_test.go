package history

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

var rome = func() *time.Location {
	l, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		panic(err)
	}
	return l
}()

//nolint:gocritic // a query is a value
func (f *fixture) file(ids []int, q ExportQuery) (string, Done) {
	f.t.Helper()
	tags, missing, err := f.Tags(context.Background(), Caller{Org: 1}, ids)
	if err != nil || len(missing) > 0 {
		f.t.Fatal(missing, err)
	}
	var b bytes.Buffer
	done, err := f.Export(context.Background(), &b, tags, q)
	if err != nil {
		f.t.Fatal(err)
	}
	return b.String(), done
}

// exportFixture: a level every 100 ms for a minute, a laboratory value from
// four hours before, a pump that stops being heard, a recipe.
func exportFixture(t *testing.T) (f *fixture, from, to time.Time) {
	f = testStore(t)
	from, to = testNow.Add(-time.Hour), testNow.Add(-59*time.Minute)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz + make_interval(secs => g / 10.0), 1, 1000.5 + g FROM generate_series(0, 599) g`, from)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1::timestamptz - interval '4 hours', 2, 8.07)`, from)
	f.exec(`INSERT INTO tag_history (time, tag_id, value, quality) VALUES ($1::timestamptz - interval '1 hour', 3, 1, 0), ($1::timestamptz + interval '20 seconds', 3, NULL, 2)`, from)
	f.exec(`INSERT INTO tag_history (time, tag_id, text_value, quality) VALUES ($1::timestamptz + interval '30050 milliseconds', 5, '=1+1', 1)`, from)
	f.exec(`UPDATE tags SET value_labels = '{"0": "Stopped", "1": "Running"}' WHERE id = 3`)
	return f, from, to
}

func TestCSVForASpreadsheet(t *testing.T) {
	f, from, to := exportFixture(t)
	out, done := f.file([]int{1, 2, 3, 5}, ExportQuery{Query: Query{Start: from, End: to, Mode: Raw, Loc: rome},
		Separator: ';', Decimal: ',', BOM: true, Lang: "it"})
	lines := strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n")
	if lines[0] != "\ufeffData e ora (Europe/Rome);UTC;Posizione;Tag;Unità;Valore;Stato;Qualità" {
		t.Errorf("%q", lines[0])
	}
	// Every reading, plus the two there were before.
	if len(lines) != 1+600+2+2 || done.Rows != 604 {
		t.Fatalf("%d lines, %+v", len(lines), done)
	}
	for _, want := range []string{
		"2026-12-23 06:00:00,000;+01:00;Plant / Line / PLC;lab;g/l;8,07;;buona",
		"2026-12-23 09:00:00,000;+01:00;Plant / Line / PLC;pump;;1;Running;buona",
		"2026-12-23 10:00:00,100;+01:00;Plant / Line / PLC;level;%;1001,5;;buona",
		"2026-12-23 10:00:20,000;+01:00;Plant / Line / PLC;pump;;;;non valida",
		"2026-12-23 10:00:30,050;+01:00;Plant / Line / PLC;recipe;;;'=1+1;incerta",
	} {
		if !strings.Contains(out, want+"\r\n") {
			t.Errorf("no line %q", want)
		}
	}
}

func TestCSVForAProgram(t *testing.T) {
	f, from, to := exportFixture(t)
	out, _ := f.file([]int{1, 2, 3}, ExportQuery{Query: Query{Start: from, End: to, Interval: Every(30 * time.Second), Functions: []Function{Average, Max}},
		ISO: true})
	rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"Time (UTC)", "level [%] · average", "level [%] · maximum", "lab [g/l] · average", "lab [g/l] · maximum", "pump · average", "pump · maximum"},
		{"2026-12-23T09:00:00.000Z", "1150.5", "1300.5", "8.07", "8.07", "1", "1"},
		{"2026-12-23T09:00:30.000Z", "1450.0833333", "1599.5", "8.07", "8.07", "", ""},
	}
	if len(rows) != 3 {
		t.Fatalf("%v", rows)
	}
	for i := range want {
		for j := range want[i] {
			if got := rows[i][j]; got != want[i][j] && (i != 2 || j != 1) {
				t.Errorf("row %d column %d: %q, want %q", i, j, got, want[i][j])
			}
		}
	}
	wide, done := f.file([]int{1, 3}, ExportQuery{Query: Query{Start: from, End: to, Mode: Raw}, Layout: "wide", ISO: true, Labels: true})
	lines := strings.Split(wide, "\r\n")
	if lines[0] != "Time (UTC),level [%],pump" || lines[1] != "2026-12-23T09:00:00.000Z,,Running" || lines[2] != "2026-12-23T09:00:00.000Z,1000.5," ||
		!strings.Contains(wide, "2026-12-23T09:00:20.000Z,1200.5,bad\r\n") || done.Rows != 601 {
		t.Errorf("%+v %q", done, lines[:4])
	}
}

//nolint:gocyclo // one file, sheet by sheet
func TestWorkbook(t *testing.T) {
	f, from, to := exportFixture(t)
	f.exec(`INSERT INTO tags (gateway_id, code, alias, data_type, eu_decimals) VALUES (1, '7', 'level', 'REAL', 3)`)
	out, _ := f.file([]int{1, 2, 3, 5}, ExportQuery{Query: Query{Start: from, End: to, Mode: Raw, Loc: rome}, Format: "xlsx", Lang: "en", User: "ann", Org: "Acme"})
	x, err := excelize.OpenReader(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(x.GetSheetList()); got != "[Info Summary Data Gaps]" {
		t.Errorf("%s", got)
	}
	data, err := x.GetRows("Data")
	if err != nil || len(data) != 605 {
		t.Fatalf("%d rows (%v)", len(data), err)
	}
	if got := strings.Join(data[4], "|"); got != "2026-12-23 10:00:00.000|+01:00|Plant / Line / PLC|level|%|1001.5||good" {
		t.Errorf("%s", got)
	}
	// (The library does not show the milliseconds; they are in the number.)
	exact, _ := x.GetRows("Data", excelize.Options{RawCellValue: true})
	if v, bad := strconv.ParseFloat(exact[4][0], 64); bad != nil || int64(math.Round(math.Mod(v, 1)*86_400_000)) != 36_000_100 {
		t.Errorf("%s is not 10:00:00.100", exact[4][0])
	}
	if p, bad := x.GetPanes("Data"); bad != nil || !p.Freeze || p.YSplit != 1 {
		t.Errorf("%+v %v", p, bad)
	}
	gaps, _ := x.GetRows("Gaps")
	if len(gaps) != 3 || gaps[1][0] != "pump" || gaps[1][2] != "2026-12-23 10:00:20.000" || gaps[1][3] != "2026-12-23 10:01:00.000" || gaps[2][0] != "recipe" {
		t.Errorf("%v", gaps)
	}
	sum, _ := x.GetRows("Summary")
	if len(sum) != 5 || strings.Join(sum[2][:13], "|") != "lab|Plant / Line / PLC|2|REAL|g/l|0|100.0|8.07|8.07|8.07|0.00|8.07|8.07" {
		t.Errorf("%v", sum[2])
	}

	out, _ = f.file([]int{1, 7}, ExportQuery{Query: Query{Start: from, End: to, Interval: Every(10 * time.Second), Loc: rome}, Format: "xlsx", Lang: "it"})
	if x, err = excelize.OpenReader(strings.NewReader(out)); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(x.GetSheetList()); got != "[Informazioni Riepilogo Dati Interruzioni Grafico]" {
		t.Errorf("%s", got)
	}
	data, _ = x.GetRows("Dati")
	if len(data) != 7 || data[0][2] != "Plant / Line / PLC / level (1, 1) [%] · media" || data[1][2] != "1050.50" {
		t.Errorf("%v", data[:2])
	}
}

func TestFilesThatCannotBeMade(t *testing.T) {
	f := testStore(t)
	tags := []*Tag{f.tag(1)}
	year := Query{Start: testNow.Add(-365 * day), End: testNow}
	for name, q := range map[string]ExportQuery{
		"no interval":    {Query: Query{Start: year.Start, End: year.End, Mode: Intervals}},
		"same signs":     {Query: year, Separator: ',', Decimal: ','},
		"format":         {Query: year, Format: "pdf"},
		"layout":         {Query: year, Layout: "deep"},
		"every second":   {Query: Query{Start: year.Start, End: year.End, Interval: Every(time.Second)}},
		"too many cells": {Query: Query{Start: year.Start, End: year.End, Interval: Every(5 * time.Second)}},
	} {
		var b bytes.Buffer
		if _, err := f.Export(context.Background(), &b, tags, q); err == nil || b.Len() > 0 {
			t.Errorf("%s: %v, %d bytes", name, err, b.Len())
		}
	}
}

// A chart whose lines are not drawn, and a table with two columns of one name,
// open as an empty page and as a workbook to repair.
func TestTheWorkbookOpens(t *testing.T) {
	f, from, to := exportFixture(t)
	f.exec(`UPDATE tags SET alias = 'UTC offset', eu_unit = '' WHERE id = 2`)
	f.exec(`UPDATE tags SET alias = 'level [%]', eu_unit = '' WHERE id = 3`)
	out, _ := f.file([]int{1, 2, 3, 5}, ExportQuery{Query: Query{Start: from, End: to, Mode: Raw, Loc: rome}, Format: "xlsx", Layout: "wide"})
	x, err := excelize.OpenReader(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := x.GetRows("Data")
	if got := strings.Join(data[0], "|"); got != "Time (Europe/Rome)|UTC offset|level [%]|UTC offset (2)|level [%] (2)|recipe" {
		t.Errorf("%s", got)
	}

	f.exec(`UPDATE tags SET alias = 'lab', eu_unit = 'g/l' WHERE id = 2`)
	out, _ = f.file([]int{1, 2, 3, 5}, ExportQuery{Query: Query{Start: from, End: to, Interval: Every(10 * time.Second), Functions: []Function{Average}, Loc: rome}, Format: "xlsx", Lang: "it"})
	z, err := zip.NewReader(strings.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	charts := 0
	for _, part := range z.File {
		if !strings.HasPrefix(part.Name, "xl/charts/chart") {
			continue
		}
		charts++
		r, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		xml, _ := io.ReadAll(r)
		if bytes.Contains(xml, []byte("<spPr><a:ln><a:noFill>")) || !bytes.Contains(xml, []byte("<a:solidFill>")) || bytes.Contains(xml, []byte("$F$2")) {
			t.Errorf("%s: %.1500s", part.Name, xml)
		}
	}
	if charts != 3 { // %, g/l and no unit; none of the recipe
		t.Errorf("%d charts", charts)
	}
	x, _ = excelize.OpenReader(strings.NewReader(out))
	if v, _ := x.GetCellValue("Informazioni", "B5"); v != "Un valore ogni 10 secondi, calcolato pesando il tempo" {
		t.Error(v)
	}
}

func TestWhatTheSummarySays(t *testing.T) {
	f, from, to := exportFixture(t)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz + make_interval(secs => g), 4, 100 + g FROM generate_series(0, 50) g`, from)
	f.exec(`INSERT INTO tags (gateway_id, code, alias, data_type, value_labels) VALUES (1, '7', 'machine', 'INT', '{"0": "Off", "2": "Fault"}')`)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 7, 0), ($1::timestamptz + interval '30 seconds', 7, 2)`, from)
	f.exec(`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, '8', 'late', 'REAL')`)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 8, 5)`, to.Add(-to.Sub(from)/4))
	out, _ := f.file([]int{1, 3, 4, 7, 8}, ExportQuery{Query: Query{Start: from, End: to, Mode: Raw}, Format: "xlsx", Labels: true})
	x, err := excelize.OpenReader(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := x.GetRows("Summary")
	cell := func(row int, head string) string {
		for i, h := range rows[0] {
			if h == head {
				if i < len(rows[row]) {
					return rows[row][i]
				}
				return ""
			}
		}
		t.Fatalf("no column %q in %v", head, rows[0])
		return ""
	}
	for _, c := range []struct {
		row        int
		head, want string
	}{
		{1, "increase", ""}, {1, "average", "1300.50"}, // a level is no counter
		{2, "average", "1.00"}, {2, "first", "Running"}, {2, "std. deviation", ""}, {2, "integral (unit × hours)", "0.01"},
		{3, "increase", "50.00"},
		{4, "average", ""}, {4, "minimum", "Off"}, {4, "maximum", "Fault"}, {4, "last", "Fault"}, {4, "increase", ""}, {4, "integral (unit × hours)", ""},
		{4, "% time with data", "100.0"}, {5, "% time with data", "25.0"},
	} {
		if got := cell(c.row, c.head); got != c.want {
			t.Errorf("%s, %s: %q, want %q", rows[c.row][0], c.head, got, c.want)
		}
	}
}

func TestManyGapsAreCounted(t *testing.T) {
	r := total{}
	for i := range int64(5) {
		r.gap(i*10, i*10+5, 3)
	}
	r.gap(60, 60, 3)
	if len(r.gaps) != 3 || r.more != 2 {
		t.Errorf("%+v", r)
	}
}

func TestIntervalsUnderASecond(t *testing.T) {
	f, from, _ := exportFixture(t)
	out, _ := f.file([]int{1}, ExportQuery{Query: Query{Start: from, End: from.Add(time.Second), Interval: Every(500 * time.Millisecond), Functions: []Function{Min}, Loc: rome},
		Separator: ';', Decimal: ','})
	if want := "2026-12-23 10:00:00,500;+01:00;1005,5\r\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q in %q", want, out)
	}
}

func TestHowManyRowsFit(t *testing.T) {
	f := testStore(t)
	f.exec(`INSERT INTO tags (gateway_id, code, alias, data_type) SELECT 1, 'x' || g, 'x' || g, 'REAL' FROM generate_series(1, 100) g`)
	ids := make([]int, 100)
	for i := range ids {
		ids[i] = 7 + i
	}
	tags, _, err := f.Tags(context.Background(), Caller{Org: 1}, ids)
	if err != nil {
		t.Fatal(err)
	}
	q := Query{Start: testNow.Add(-100_000 * time.Minute), End: testNow, Interval: Every(time.Minute), Functions: []Function{Average, Min, Max}}
	for layout, want := range map[string]TooBig{"wide": {Rows: 100_000, Max: maxCells / 300}, "long": {Rows: 10_000_000, Max: MaxCSVRows}} {
		var big *TooBig
		if _, err := f.Export(context.Background(), io.Discard, tags, ExportQuery{Query: q, Layout: layout}); !errors.As(err, &big) || *big != want {
			t.Errorf("%s: %v, want %+v", layout, err, want)
		}
	}
}

// The readings of a year ago are gone, their hours are still there: a file of
// readings that begins then would begin later without saying so.
func TestReadingsThatAreNoLongerKept(t *testing.T) {
	f := testStore(t)
	if !f.timescale {
		t.Skip("without rollups nothing is left of the readings that are gone")
	}
	f.exec(`INSERT INTO global_settings (key, value) VALUES ('historian_retention_days', '30') ON CONFLICT (key) DO UPDATE SET value = '30'`)
	old := testNow.Add(-40 * day)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz + make_interval(mins => g), 1, g FROM generate_series(0, 1439) g`, old)
	f.exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ($1::timestamptz - interval '60 days', 2, 5), ($2, 2, 6)`, old, testNow.Add(-time.Hour))
	f.refresh()
	tags := []*Tag{f.tag(1), f.tag(2)}
	export := func(q Query) error {
		q.End = testNow
		_, err := f.Export(context.Background(), io.Discard, tags, ExportQuery{Query: q})
		return err
	}
	if err := export(Query{Start: old, Mode: Raw}); err != nil {
		t.Errorf("the readings are still there: %v", err)
	}
	f.exec(`DELETE FROM tag_history WHERE time < $1`, testNow.Add(-30*day))
	var gone *NotKept
	if err := export(Query{Start: old, Mode: Raw}); !errors.As(err, &gone) || gone.Interval != "1h" || !gone.Since.After(old) {
		t.Errorf("%v", err)
	}
	if err := export(Query{Start: old, Interval: Every(15 * time.Minute)}); !errors.As(err, &gone) || gone.Interval != "1h" {
		t.Errorf("%v", err)
	}
	if err := export(Query{Start: old.Add(-70 * day), Interval: Every(time.Hour)}); !errors.As(err, &gone) || gone.Interval != "1d" {
		t.Errorf("%v", err)
	}
	for _, q := range []Query{
		{Start: old, Interval: Every(time.Hour)}, {Start: old.Add(-70 * day), Interval: Every(day)}, {Start: testNow.Add(-day), Mode: Raw},
		{Start: old.Add(2 * day), Mode: Raw}, // nothing is missing: there was nothing
	} {
		if err := export(q); err != nil {
			t.Errorf("%+v: %v", q, err)
		}
	}
}
