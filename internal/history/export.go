package history

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
)

// ExportQuery asks for a file.
type ExportQuery struct {
	Query         // Mode is Raw or Intervals
	Format string // csv or xlsx
	Layout string // wide: a column per tag; long: a row per tag and instant
	// Labels writes the names of the states ("Running") in place of their
	// numbers.
	Labels bool

	// Of a CSV file.
	Separator rune // , ; or tab
	Decimal   byte // . or ,
	BOM       bool // so that Excel reads it as UTF-8
	ISO       bool // times as 2026-12-24T18:00:00.000+01:00

	Lang string // of the headings: it or en

	// What the Info sheet says of who made it.
	Org, User string
}

// Limits of a file.
const (
	MaxExportTags = 200
	MaxCSVRows    = 5_000_000
	MaxXLSXRows   = 1_000_000 // a sheet has 1,048,576
	maxCells      = 20_000_000
)

// TooBig says why a file cannot be made, and how many rows it would have.
type TooBig struct {
	Rows, Max int64
}

func (e *TooBig) Error() string {
	return fmt.Sprintf("the file would have about %d rows, more than the %d allowed: ask for a shorter period, fewer tags or a longer interval", e.Rows, e.Max)
}

// NotKept says that the period begins where what was asked for is no longer
// kept, and only values over longer intervals are left.
type NotKept struct {
	Since    time.Time // from when on it is there
	Interval string    // the shortest one there are values of in the whole period
}

func (e *NotKept) Error() string {
	return fmt.Sprintf("before %s only values over %s or longer are kept: ask for such an interval, or for a period that begins then",
		e.Since.Format("2006-01-02 15:04"), e.Interval)
}

// Check fills in what was left out and refuses what cannot be written.
func (q *ExportQuery) Check() error {
	switch q.Format {
	case "":
		q.Format = "csv"
	case "csv", "xlsx":
	default:
		return fmt.Errorf("unknown format %q: use csv or xlsx", q.Format)
	}
	if q.Mode == "" || q.Mode == Auto {
		q.Mode = Raw
		if !q.Interval.IsZero() || len(q.Functions) > 0 {
			q.Mode = Intervals
		}
	}
	if q.Mode == Intervals && q.Interval.IsZero() {
		return fmt.Errorf("an interval is required (15m, 1h, 1d)")
	}
	if err := q.Query.Check(); err != nil {
		return err
	}
	switch q.Layout {
	case "":
		if q.Layout = "wide"; q.Mode == Raw {
			q.Layout = "long"
		}
	case "wide", "long":
	default:
		return fmt.Errorf("unknown layout %q: use wide or long", q.Layout)
	}
	if q.Separator == 0 {
		q.Separator = ','
	}
	if q.Decimal == 0 {
		q.Decimal = '.'
	}
	if !strings.ContainsRune(",;\t", q.Separator) || q.Decimal != '.' && q.Decimal != ',' {
		return fmt.Errorf("the separator is a comma, a semicolon or a tab, the decimal sign a point or a comma")
	}
	if rune(q.Decimal) == q.Separator {
		return fmt.Errorf("the separator and the decimal sign cannot be the same")
	}
	if q.Lang != "it" {
		q.Lang = "en"
	}
	return nil
}

// precise reports times that need their thousandths.
func (q *ExportQuery) precise() bool { return q.Mode == Raw || q.Interval.d%time.Second != 0 }

// Done is what a file holds.
type Done struct {
	Rows     int64
	Readings int64
}

// record is one row of a file: an instant and the values of its columns.
type record struct {
	at    int64
	tag   int // of a long layout, its index; -1 in a wide one
	cells []cell
}

// cell is a value to write: a number, a name, or nothing.
type cell struct {
	v    float64
	text string
	kind byte // 0 nothing, 'n' number, 't' text, 'b' a bad reading
}

func numberCell(v float64) cell {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return cell{}
	}
	return cell{v: v, kind: 'n'}
}

// column of a file.
type column struct {
	title    string
	unit     string
	decimals int // -1: as it is
	numeric  bool
}

// sheet is where the rows go: a CSV file or a workbook.
type sheet interface {
	begin(columns []column) error
	row(r *record) error
}

// words of the headings.
//
//nolint:dupl // the same words in two languages
var words = map[string]map[string]string{
	"it": {
		"time": "Data e ora", "offset": "UTC", "tag": "Tag", "path": "Posizione", "unit": "Unità", "value": "Valore", "state": "Stato", "quality": "Qualità",
		"good": "buona", "uncertain": "incerta", "bad": "non valida",
		"average": "media", "min": "minimo", "max": "massimo", "range": "escursione", "stddev": "dev. standard", "first": "iniziale", "last": "finale",
		"delta": "variazione", "increase": "incremento", "integral": "integrale", "count": "letture", "percent_good": "% valida", "sample_average": "media delle letture",
		"info": "Informazioni", "summary": "Riepilogo", "data": "Dati", "gaps": "Interruzioni", "chart": "Grafico",
		"from": "Dal", "to": "Al", "zone": "Fuso orario", "content": "Contenuto", "raw": "Letture come sono state registrate",
		"every": "Un valore ogni %s, calcolato pesando il tempo", "rows": "Righe", "readings": "Letture valide", "made": "Creato il", "by": "Creato da", "org": "Azienda",
		"boundary": "La prima riga di ogni tag può essere anteriore al periodo: è l'ultima lettura prima dell'inizio, quella che dice quanto valeva il tag in quel momento.",
		"opening":  "La prima riga dice quanto valeva ogni tag all'inizio del periodo. Una cella vuota è un istante in cui quel tag non ha avuto letture.",
		"empty":    "Una cella vuota è un periodo senza valore valido.",
		"address":  "Indirizzo", "type": "Tipo", "min_at": "Minimo il", "max_at": "Massimo il", "longest": "Silenzio più lungo (h)", "duration": "Durata (h)",
		"unit_hours": "unità × ore", "with_data": "% tempo con dati", "more_gaps": "e altre %d interruzioni, che qui non sono elencate",
	},
	"en": {
		"time": "Time", "offset": "UTC offset", "tag": "Tag", "path": "Location", "unit": "Unit", "value": "Value", "state": "State", "quality": "Quality",
		"good": "good", "uncertain": "uncertain", "bad": "bad",
		"average": "average", "min": "minimum", "max": "maximum", "range": "range", "stddev": "std. deviation", "first": "first", "last": "last",
		"delta": "change", "increase": "increase", "integral": "integral", "count": "readings", "percent_good": "% good", "sample_average": "average of the readings",
		"info": "Info", "summary": "Summary", "data": "Data", "gaps": "Gaps", "chart": "Chart",
		"from": "From", "to": "To", "zone": "Time zone", "content": "Content", "raw": "Readings as they were stored",
		"every": "One value every %s, weighted by time", "rows": "Rows", "readings": "Good readings", "made": "Created", "by": "Created by", "org": "Organization",
		"boundary": "The first row of a tag may be earlier than the period: it is the last reading before it, which says what the value was when it began.",
		"opening":  "The first row says what each tag was worth when the period began. An empty cell is an instant at which that tag had no reading.",
		"empty":    "An empty cell is a time without a usable value.",
		"address":  "Address", "type": "Type", "min_at": "Minimum at", "max_at": "Maximum at", "longest": "Longest silence (h)", "duration": "Duration (h)",
		"unit_hours": "unit × hours", "with_data": "% time with data", "more_gaps": "and %d more gaps that are not listed here",
	},
}

func (q *ExportQuery) word(k string) string { return words[q.Lang][k] }

// words is the interval as it follows "every": "15 minuti", "hour".
func (iv Interval) words(lang string) string {
	names := map[string][2]string{
		"ms": {"ms", "ms"}, "s": {"second", "seconds"}, "m": {"minute", "minutes"}, "h": {"hour", "hours"},
		"d": {"day", "days"}, "w": {"week", "weeks"}, "mo": {"month", "months"}, "y": {"year", "years"},
	}
	if lang == "it" {
		names = map[string][2]string{
			"ms": {"ms", "ms"}, "s": {"secondo", "secondi"}, "m": {"minuto", "minuti"}, "h": {"ora", "ore"},
			"d": {"giorno", "giorni"}, "w": {"settimana", "settimane"}, "mo": {"mese", "mesi"}, "y": {"anno", "anni"},
		}
	}
	s := iv.String()
	n := strings.TrimRight(s, "abcdefghijklmnopqrstuvwxyz")
	name := names[s[len(n):]]
	if n == "1" {
		return name[0]
	}
	return n + " " + name[1]
}

// headings are the tags' names, with their location, and then their address,
// where two would be alike: a column has a name of its own.
func headings(tags []*Tag) []string {
	out := make([]string, len(tags))
	for _, name := range []func(*Tag) string{
		func(t *Tag) string { return t.Name },
		func(t *Tag) string { return t.Path + " / " + t.Name },
		func(t *Tag) string { return fmt.Sprintf("%s / %s (%s, %d)", t.Path, t.Name, t.Code, t.ID) },
	} {
		n := map[string]int{}
		for i, t := range tags {
			if out[i] == "" {
				n[strings.ToLower(name(t))]++
			}
		}
		for i, t := range tags {
			if s := name(t); out[i] == "" && n[strings.ToLower(s)] == 1 {
				out[i] = s
			}
		}
	}
	return out
}

// Export writes the file. Nothing is left out in silence: what does not fit
// is an error before the first byte.
//
//nolint:gocritic // a copy: what is missing in the request is filled in here
func (s *Store) Export(ctx context.Context, w io.Writer, tags []*Tag, q ExportQuery) (Done, error) {
	if err := q.Check(); err != nil {
		return Done{}, err
	}
	if len(tags) == 0 || len(tags) > MaxExportTags {
		return Done{}, fmt.Errorf("between 1 and %d tags", MaxExportTags)
	}
	if err := s.stillKept(ctx, tags, &q); err != nil {
		return Done{}, err
	}
	if err := s.fits(ctx, tags, &q); err != nil {
		return Done{}, err
	}
	if q.Format == "xlsx" {
		return s.workbook(ctx, w, tags, &q)
	}
	out := &csvFile{w: bufio.NewWriterSize(w, 1<<16), q: &q, tags: tags, names: headings(tags)}
	if q.BOM {
		_, _ = out.w.WriteString("\ufeff")
	}
	done, err := s.write(ctx, out, tags, &q)
	if err != nil {
		return done, err
	}
	return done, out.w.Flush()
}

// stillKept refuses a period of which only rollups longer than what was asked
// for are left: the file would lack its beginning, or have the value of an
// hour in its first minute.
func (s *Store) stillKept(ctx context.Context, tags []*Tag, q *ExportQuery) error {
	k, err := s.keeps(ctx)
	if err != nil {
		return err
	}
	need := raw
	for l := minute; q.Mode == Intervals && l <= dayLevel; l++ {
		if q.Interval.Approx().Milliseconds() >= levels[l].width {
			need = l
		}
	}
	start, since := q.Start.UnixMilli(), k.since[need]
	if start >= since {
		return nil
	}
	var gone bool
	if err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM tag_history_1d d WHERE d.tag_id = ANY($1) AND d.last_time >= $2 AND d.last_time < $3
			AND ($4 OR NOT EXISTS (SELECT 1 FROM tag_history h WHERE h.tag_id = d.tag_id AND h.time = d.last_time)))`,
		ids(tags), ts(start), ts(min(since, q.End.UnixMilli())), q.Mode == Intervals).Scan(&gone); err != nil {
		return err
	}
	if !gone {
		return nil
	}
	e := &NotKept{Since: time.UnixMilli(since).In(q.Loc), Interval: "1h"}
	if start < k.since[hour] {
		e.Interval = "1d"
	}
	return e
}

// fits refuses a file that would be too long. The number of readings is an
// estimate (the rollups' counts, where there are rollups).
func (s *Store) fits(ctx context.Context, tags []*Tag, q *ExportQuery) error {
	most := int64(MaxCSVRows)
	if q.Format == "xlsx" {
		most = MaxXLSXRows
	}
	var rows int64
	if q.Mode == Intervals {
		b, err := q.Interval.Bounds(q.Start, q.End, q.Loc)
		if err != nil {
			return err
		}
		rows = int64(len(b) - 1)
		columns := int64(len(tags) * len(q.Functions))
		if q.Layout == "long" {
			rows *= int64(len(tags))
			columns = int64(len(q.Functions))
		}
		most = min(most, maxCells/columns)
	} else {
		n, err := s.CountReadings(ctx, tags, q.Start, q.End)
		if err != nil {
			return err
		}
		rows = n
	}
	if rows > most {
		return &TooBig{Rows: rows, Max: most}
	}
	return nil
}

func ids(tags []*Tag) pq.Int64Array {
	out := make(pq.Int64Array, len(tags))
	for i, t := range tags {
		out[i] = int64(t.ID)
	}
	return out
}

// CountReadings is about how many readings some tags have in a window.
func (s *Store) CountReadings(ctx context.Context, tags []*Tag, start, end time.Time) (int64, error) {
	k, err := s.keeps(ctx)
	if err != nil {
		return 0, err
	}
	q := `SELECT count(*) FROM tag_history WHERE tag_id = ANY($1) AND time >= $2 AND time < $3`
	switch d := end.Sub(start); {
	case k.rollups && d >= 2*day:
		q = `SELECT COALESCE(sum(sample_count), 0)::bigint FROM tag_history_1h WHERE tag_id = ANY($1) AND bucket >= $2 AND bucket < $3`
	case k.rollups && d >= 2*time.Hour:
		q = `SELECT COALESCE(sum(sample_count), 0)::bigint FROM tag_history_1m WHERE tag_id = ANY($1) AND bucket >= $2 AND bucket < $3`
	}
	var n int64
	err = s.db.QueryRowContext(ctx, q, ids(tags), start, end).Scan(&n)
	return n, err
}

func (s *Store) write(ctx context.Context, out sheet, tags []*Tag, q *ExportQuery) (Done, error) {
	if q.Mode == Intervals {
		return s.writeIntervals(ctx, out, tags, q)
	}
	return s.writeReadings(ctx, out, tags, q)
}

func (s *Store) writeIntervals(ctx context.Context, out sheet, tags []*Tag, q *ExportQuery) (Done, error) {
	series, err := s.Query(ctx, tags, q.Query)
	if err != nil {
		return Done{}, err
	}
	v := &intervals{out: out, q: q, series: series}
	for _, sr := range series {
		if len(sr.Times) > len(v.times) {
			v.times = sr.Times
		}
	}
	if q.Layout == "wide" {
		err = v.wide(headings(tags))
	} else {
		err = v.long()
	}
	if err == nil {
		err = ctx.Err()
	}
	return Done{Rows: v.rows}, err
}

// intervals of a file: the functions of each tag, one row per interval (wide)
// or per interval and tag (long).
type intervals struct {
	out    sheet
	q      *ExportQuery
	series []*Series
	times  []int64
	rows   int64
}

func (v *intervals) cell(sr *Series, f Function, i int) cell {
	c := sr.Columns[string(f)]
	if i >= len(c) {
		return cell{}
	}
	if f == First || f == Last || f == Min || f == Max {
		return sr.cell(c[i], sr.Texts, v.q.Labels)
	}
	return numberCell(c[i])
}

func (v *intervals) wide(names []string) error {
	var cols []column
	for i, sr := range v.series {
		for _, f := range v.q.Functions {
			title := names[i]
			if u := f.Unit(sr.Unit); u != "" {
				title += " [" + u + "]"
			}
			if len(v.q.Functions) > 1 || f != Average {
				title += " · " + v.q.word(string(f))
			}
			cols = append(cols, column{title: title, unit: f.Unit(sr.Unit), decimals: f.decimals(sr.Tag), numeric: !sr.Text() || f == Count || f == PercentGood})
		}
	}
	if err := v.out.begin(cols); err != nil {
		return err
	}
	r := &record{tag: -1, cells: make([]cell, len(cols))}
	for i, t := range v.times {
		r.at, r.cells = t, r.cells[:0]
		for _, sr := range v.series {
			for _, f := range v.q.Functions {
				r.cells = append(r.cells, v.cell(sr, f, i))
			}
		}
		if err := v.out.row(r); err != nil {
			return err
		}
		v.rows++
	}
	return nil
}

func (v *intervals) long() error {
	cols := []column{{title: v.q.word("path")}, {title: v.q.word("tag")}, {title: v.q.word("unit")}}
	for _, f := range v.q.Functions {
		cols = append(cols, column{title: v.q.word(string(f)), decimals: -1, numeric: true})
	}
	if err := v.out.begin(cols); err != nil {
		return err
	}
	for i, t := range v.times {
		for k, sr := range v.series {
			r := &record{at: t, tag: k, cells: []cell{{text: sr.Path, kind: 't'}, {text: sr.Name, kind: 't'}, {text: sr.Unit, kind: 't'}}}
			for _, f := range v.q.Functions {
				r.cells = append(r.cells, v.cell(sr, f, i))
			}
			if err := v.out.row(r); err != nil {
				return err
			}
			v.rows++
		}
	}
	return nil
}

// decimals to show a function's values of a tag with.
func (f Function) decimals(t *Tag) int {
	switch f {
	case Count:
		return 0
	case PercentGood:
		return 1
	case Average, StdDev, Integral, SampleAverage:
		return max(t.Decimals, 2)
	}
	return t.Decimals
}

// cell of a value of a tag: its name when it has one and names were asked for.
func (t *Tag) cell(v float64, names []string, labels bool) cell {
	if math.IsNaN(v) {
		return cell{}
	}
	if t.Text() || labels {
		if l := t.label(v, names); l != "" || t.Text() {
			return cell{text: l, kind: 't'}
		}
	}
	return numberCell(v)
}

// slice is about how many readings one statement returns: a file takes as
// many as it needs, and none of them lives long.
const slice = 200_000

// eachReading goes through the readings of several tags in time order. The
// texts of STRING tags are in x.
func (s *Store) eachReading(ctx context.Context, tags []*Tag, start, end time.Time, x *texts, each func(i int, g *group) error) error {
	index := make(map[int]int, len(tags))
	for i, t := range tags {
		index[t.ID] = i
	}
	n, err := s.CountReadings(ctx, tags, start, end)
	if err != nil {
		return err
	}
	lo, hi := start.UnixMilli(), end.UnixMilli()
	step := max((hi-lo)*slice/max(n, slice), 1000)
	for ; lo < hi; lo += step {
		if err := func() error {
			rows, err := s.db.QueryContext(ctx, `SELECT tag_id, `+rawColumns+` FROM tag_history
				WHERE tag_id = ANY($1) AND time >= $2 AND time < $3 ORDER BY time, tag_id`, ids(tags), ts(lo), ts(min(lo+step, hi)))
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				i, g, err := scanTagged(rows, tags, index, x)
				if err != nil {
					return err
				}
				if err := each(i, &g); err != nil {
					return err
				}
			}
			return rows.Err()
		}(); err != nil {
			return err
		}
	}
	return nil
}

func scanTagged(rows *sql.Rows, tags []*Tag, index map[int]int, x *texts) (int, group, error) {
	var (
		id, quality int
		t           int64
		v           sql.NullFloat64
		text        sql.NullString
	)
	if err := rows.Scan(&id, &t, &v, &quality, &text); err != nil {
		return 0, group{}, err
	}
	i := index[id]
	return i, asGroup(tags[i], t, v, quality, text, x), nil
}

func (s *Store) writeReadings(ctx context.Context, out sheet, tags []*Tag, q *ExportQuery) (Done, error) {
	v := &stored{out: out, q: q, tags: tags}
	// The reading each tag begins the period with.
	first := make([]*group, len(tags))
	for i, t := range tags {
		b, err := s.before(ctx, t, q.Start.UnixMilli(), &v.x)
		if err != nil {
			return v.done, err
		}
		first[i] = b
	}
	emit := v.wide
	if q.Layout == "long" {
		emit = v.long
	}
	if err := v.begin(first); err != nil {
		return v.done, err
	}
	if err := s.eachReading(ctx, tags, q.Start, q.End, &v.x, emit); err != nil {
		return v.done, err
	}
	return v.done, v.flush()
}

// stored is the readings of a file, as they were stored: one row each (long),
// or one per instant with a column per tag (wide).
type stored struct {
	out     sheet
	q       *ExportQuery
	tags    []*Tag
	x       texts
	done    Done
	r       record // of a wide layout, the row being filled
	pending bool
}

// begin writes the headings, and the reading each tag begins the period with.
func (v *stored) begin(first []*group) error {
	if v.q.Layout == "long" {
		if err := v.out.begin([]column{{title: v.q.word("path")}, {title: v.q.word("tag")}, {title: v.q.word("unit")},
			{title: v.q.word("value"), decimals: -1, numeric: true}, {title: v.q.word("state")}, {title: v.q.word("quality")}}); err != nil {
			return err
		}
		for i, g := range first {
			if g != nil {
				if err := v.long(i, g); err != nil {
					return err
				}
			}
		}
		return nil
	}
	cols, names := make([]column, len(v.tags)), headings(v.tags)
	for i, t := range v.tags {
		cols[i] = column{title: names[i], decimals: t.Decimals, numeric: !t.Text()}
		if t.Unit != "" {
			cols[i].title += " [" + t.Unit + "]"
		}
	}
	if err := v.out.begin(cols); err != nil {
		return err
	}
	// The values the period begins with, all in its first row.
	v.r = record{at: v.q.Start.UnixMilli(), tag: -1, cells: make([]cell, len(v.tags))}
	for i, g := range first {
		if g != nil {
			v.r.cells[i], v.pending = v.cell(i, g), true
		}
	}
	return v.flush()
}

func (v *stored) cell(i int, g *group) cell {
	if math.IsNaN(g.last) {
		return cell{kind: 'b'}
	}
	return v.tags[i].cell(g.last, v.x.names, v.q.Labels)
}

func (v *stored) long(i int, g *group) error {
	t := v.tags[i]
	r := record{at: g.t1, tag: i, cells: []cell{{text: t.Path, kind: 't'}, {text: t.Name, kind: 't'}, {text: t.Unit, kind: 't'}, {}, {}, {kind: 't'}}}
	switch {
	case math.IsNaN(g.last):
		r.cells[5].text = v.q.word("bad")
	case g.uncertain > 0:
		r.cells[5].text = v.q.word("uncertain")
	default:
		r.cells[5].text = v.q.word("good")
	}
	if !math.IsNaN(g.last) {
		v.done.Readings++
		if !t.Text() {
			r.cells[3] = numberCell(g.last)
		}
		if l := t.label(g.last, v.x.names); l != "" {
			r.cells[4] = cell{text: l, kind: 't'}
		}
	}
	v.done.Rows++
	return v.out.row(&r)
}

// wide adds a reading to the row of its instant, and begins another row when a
// tag has two readings in the same millisecond.
func (v *stored) wide(i int, g *group) error {
	if g.t0 != v.r.at || v.r.cells[i].kind != 0 {
		if err := v.flush(); err != nil {
			return err
		}
	}
	v.r.at, v.r.cells[i], v.pending = g.t0, v.cell(i, g), true
	if !math.IsNaN(g.last) {
		v.done.Readings++
	}
	return nil
}

func (v *stored) flush() error {
	if !v.pending {
		return nil
	}
	v.done.Rows++
	if err := v.out.row(&v.r); err != nil {
		return err
	}
	clear(v.r.cells)
	v.pending = false
	return nil
}

// csvFile writes comma separated values, or whatever separates them where the
// file will be opened.
type csvFile struct {
	w     *bufio.Writer
	q     *ExportQuery
	tags  []*Tag
	names []string
	buf   []byte
}

func (f *csvFile) begin(cols []column) error {
	line := []string{f.q.word("time") + " (" + f.q.Loc.String() + ")"}
	if !f.q.ISO {
		line = append(line, f.q.word("offset"))
	}
	for _, c := range cols {
		line = append(line, c.title)
	}
	for i, s := range line {
		if i > 0 {
			_, _ = f.w.WriteRune(f.q.Separator)
		}
		f.buf = f.quoted(f.buf[:0], s)
		_, _ = f.w.Write(f.buf)
	}
	_, err := f.w.WriteString("\r\n")
	return err
}

func (f *csvFile) quoted(b []byte, s string) []byte {
	s = csvsafe.Cell(s)
	if !strings.ContainsAny(s, "\"\r\n") && !strings.ContainsRune(s, f.q.Separator) && s == strings.TrimSpace(s) {
		return append(b, s...)
	}
	b = append(b, '"')
	b = append(b, strings.ReplaceAll(s, `"`, `""`)...)
	return append(b, '"')
}

func (f *csvFile) row(r *record) error {
	b, t := f.buf[:0], time.UnixMilli(r.at).In(f.q.Loc)
	if f.q.ISO {
		b = t.AppendFormat(b, "2006-01-02T15:04:05.000Z07:00")
	} else {
		layout := "2006-01-02 15:04:05"
		if f.q.precise() { // always, so that a column has one form
			layout += string(rune(f.q.Decimal)) + "000"
		}
		b = t.AppendFormat(b, layout)
		b = append(b, string(f.q.Separator)...)
		b = t.AppendFormat(b, "-07:00")
	}
	for _, c := range r.cells {
		b = append(b, string(f.q.Separator)...)
		switch c.kind {
		case 'n':
			n := len(b)
			b = strconv.AppendFloat(b, c.v, 'f', -1, 64)
			if f.q.Decimal != '.' {
				for ; n < len(b); n++ {
					if b[n] == '.' {
						b[n] = f.q.Decimal
					}
				}
			}
		case 't':
			b = f.quoted(b, c.text)
		case 'b':
			b = f.quoted(b, f.q.word("bad"))
		}
	}
	b = append(b, "\r\n"...)
	f.buf = b
	_, err := f.w.Write(b)
	return err
}
