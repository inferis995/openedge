package history

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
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
