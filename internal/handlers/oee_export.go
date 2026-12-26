package handlers

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// OEEExportHandler writes the OEE's figures to CSV files, as the historian
// writes its own: times on the plant's clock, whose zone the heading names,
// with the offset beside them; commas between the cells and a point before
// the decimals; an empty cell where nothing is known.
type OEEExportHandler struct {
	db     *sql.DB
	oee    *OEEHandler
	losses *LossesHandler
}

func NewOEEExportHandler(db *sql.DB, oee *OEEHandler, losses *LossesHandler) *OEEExportHandler {
	return &OEEExportHandler{db: db, oee: oee, losses: losses}
}

// The words of the files, by language.
//
//nolint:dupl // the same keys in two languages
var oeeWords = map[string]map[string]string{
	"it": {
		"line": "Linea", "all": "Tutte le linee", "period": "Periodo", "start": "Inizio", "end": "Fine", "date": "Data", "shift": "Turno",
		"hour": "ora", "day": "giorno", "offset": "UTC",
		"availability": "Disponibilità %", "performance": "Prestazioni %", "quality": "Qualità %",
		"planned": "Minuti pianificati", "known": "Minuti noti", "run": "Minuti in marcia", "down": "Minuti di fermo", "coverage": "Copertura %",
		"produced": "Pezzi prodotti", "good": "Pezzi buoni", "checked": "Pezzi controllati",
		"category": "Categoria", "pillar": "Fattore", "duration": "Durata (min)", "source": "Origine", "notes": "Note",
		"alarm": "allarme", "maintenance": "manutenzione", "no_run_tag": "tag di marcia",
		"p_availability": "disponibilità", "p_performance": "prestazioni", "p_quality": "qualità",
		"id": "ID", "description": "Descrizione", "area": "Area", "enabled": "Attivo", "window": "Finestra (min)", "target": "Obiettivo OEE %",
		"pph": "Pezzi/ora attesi", "respect_shifts": "Segue i turni", "respect_maintenance": "Esclude la manutenzione",
		"run_tag": "Tag di marcia", "run_from": "In marcia da", "run_to": "In marcia fino a", "produced_tag": "Tag pezzi prodotti", "good_tag": "Tag pezzi buoni",
		"stops_from": "Senza tag di marcia, fermi da", "values": "valori insoliti", "alarms": "allarmi",
		"yes": "sì", "no": "no",
	},
	"en": {
		"line": "Line", "all": "All lines", "period": "Period", "start": "Start", "end": "End", "date": "Date", "shift": "Shift",
		"hour": "hour", "day": "day", "offset": "UTC offset",
		"availability": "Availability %", "performance": "Performance %", "quality": "Quality %",
		"planned": "Planned minutes", "known": "Known minutes", "run": "Running minutes", "down": "Downtime minutes", "coverage": "Coverage %",
		"produced": "Pieces produced", "good": "Good pieces", "checked": "Pieces checked",
		"category": "Category", "pillar": "Factor", "duration": "Duration (min)", "source": "Source", "notes": "Notes",
		"alarm": "alarm", "maintenance": "maintenance", "no_run_tag": "run tag",
		"p_availability": "availability", "p_performance": "performance", "p_quality": "quality",
		"id": "ID", "description": "Description", "area": "Area", "enabled": "Enabled", "window": "Window (min)", "target": "OEE target %",
		"pph": "Expected pieces/hour", "respect_shifts": "Follows the shifts", "respect_maintenance": "Leaves maintenance out",
		"run_tag": "Run tag", "run_from": "Running from", "run_to": "Running to", "produced_tag": "Pieces produced tag", "good_tag": "Good pieces tag",
		"stops_from": "Without a run tag, stops from", "values": "unusual values", "alarms": "alarms",
		"yes": "yes", "no": "no",
	},
}

// oeeCSV is a file being written.
type oeeCSV struct {
	out   *csv.Writer
	words map[string]string
	loc   *time.Location
	cells []string
}

// fileOf is the name of a file about a period.
func fileOf(what string, from, to time.Time) string {
	return fmt.Sprintf("%s_%s_%s.csv", what, from.Format(time.DateOnly), to.Format(time.DateOnly))
}

// newOEECSV begins the file of a request. Its times are on the clock of loc.
func newOEECSV(c *gin.Context, name string, loc *time.Location) *oeeCSV {
	words, ok := oeeWords[strings.ToLower(c.DefaultQuery("lang", "it"))]
	if !ok {
		words = oeeWords["it"]
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	c.Status(http.StatusOK)
	_, _ = c.Writer.WriteString("\xEF\xBB\xBF") // spreadsheets read UTF-8 by it
	f := &oeeCSV{out: csv.NewWriter(c.Writer), words: words, loc: loc}
	f.out.UseCRLF = true
	return f
}

// text adds cells of text, which a spreadsheet will not take for a formula.
func (f *oeeCSV) text(cells ...string) *oeeCSV {
	f.cells = append(f.cells, csvsafe.Row(cells)...)
	return f
}

// word adds words in the language of the file.
func (f *oeeCSV) word(keys ...string) *oeeCSV {
	for _, k := range keys {
		w, ok := f.words[k]
		if !ok {
			w = k
		}
		f.text(w)
	}
	return f
}

// number adds a figure, empty when it is not known.
func (f *oeeCSV) number(v *float64, decimals int) *oeeCSV {
	cell := ""
	if v != nil {
		cell = strconv.FormatFloat(*v, 'f', decimals, 64)
	}
	f.cells = append(f.cells, cell)
	return f
}

// whole adds an id or a count, empty when there is none.
func (f *oeeCSV) whole(v *int) *oeeCSV {
	cell := ""
	if v != nil {
		cell = strconv.Itoa(*v)
	}
	f.cells = append(f.cells, cell)
	return f
}

// moments are the headings of times: which clock they are on, and its offset.
func (f *oeeCSV) moments(keys ...string) *oeeCSV {
	for _, k := range keys {
		f.text(fmt.Sprintf("%s (%s)", f.words[k], f.loc), f.words["offset"])
	}
	return f
}

// moment adds an instant on the file's clock, and the offset it then had.
func (f *oeeCSV) moment(t *time.Time) *oeeCSV {
	if t == nil {
		f.cells = append(f.cells, "", "")
		return f
	}
	at := t.In(f.loc)
	f.cells = append(f.cells, at.Format("2006-01-02 15:04"), at.Format("-07:00"))
	return f
}

func (f *oeeCSV) end() {
	_ = f.out.Write(f.cells)
	f.cells = f.cells[:0]
}

// figures adds the headings (r nil) or the figures of a row.
func (f *oeeCSV) figures(r *HistoryRow) {
	if r == nil {
		f.text("OEE %").word("availability", "performance", "quality", "planned", "known", "run", "down", "coverage", "produced", "good", "checked").end()
		return
	}
	run, down := &r.RunMin, &r.DowntimeMin
	if r.Coverage == nil { // nothing measures the running time
		run, down = nil, nil
	}
	f.number(r.OEE, 1).number(r.Availability, 1).number(r.Performance, 1).number(r.Quality, 1).
		number(&r.PlannedMin, 1).number(&r.KnownMin, 1).number(run, 1).number(down, 1).number(r.Coverage, 1).
		number(r.PiecesProduced, 0).number(r.PiecesGood, 0).number(r.PiecesChecked, 0).end()
}

func (f *oeeCSV) line(r *HistoryRow) *oeeCSV {
	if r.ProfileID == nil {
		return f.word("all")
	}
	return f.text(r.ProfileName)
}

// ExportHistoryCSV GET /api/oee/export/history.csv?from=&to=[&bucket=hour|day]
// [&profile_id=] — every line of the organization, and all of them together,
// or the one asked for.
func (h *OEEExportHandler) ExportHistoryCSV(c *gin.Context) {
	size := c.DefaultQuery("bucket", bucketHour)
	if size != bucketHour && size != bucketDay {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bucket must be hour|day"})
		return
	}
	target, ok := historyTargetOf(c, h.db)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc := h.oee.zoneOf(ctx, target.org)
	from, to, ok := oeeRange(c, loc)
	if !ok {
		return
	}
	pred, arg := "($4::int IS NULL OR h.org_id = $4)", any(target.org)
	if target.profileID != nil {
		pred, arg = target.where(4)
	}
	rows, err := h.oee.rows(ctx, loc, `h.bucket_size = $1 AND h.bucket_start >= $2 AND h.bucket_start < $3 AND `+pred, size, from, to, arg)
	if err != nil {
		oeeFailed(c, "OEE history", err)
		return
	}
	f := newOEECSV(c, fileOf("oee_history", from, to), loc)
	f.word("line", "period").moments("start", "end").word("shift").figures(nil)
	for i := range rows {
		r := &rows[i]
		f.line(r).word(r.BucketSize).moment(&r.BucketStart).moment(r.BucketEnd).text(r.ShiftName).figures(r)
	}
	f.out.Flush()
}

// ExportByShiftCSV GET /api/oee/export/by-shift.csv?from=&to=[&profile_id=].
func (h *OEEExportHandler) ExportByShiftCSV(c *gin.Context) {
	target, ok := historyTargetOf(c, h.db)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc := h.oee.zoneOf(ctx, target.org)
	from, to, ok := oeeRange(c, loc)
	if !ok {
		return
	}
	rows, err := h.oee.period(ctx, loc, target, bucketShift, from, to)
	if err != nil {
		oeeFailed(c, "OEE history", err)
		return
	}
	f := newOEECSV(c, fileOf("oee_by_shift", from, to), loc)
	f.word("line", "date", "shift").moments("start", "end").figures(nil)
	for i := range rows {
		r := &rows[i]
		f.line(r).text(r.Date, r.ShiftName).moment(&r.BucketStart).moment(r.BucketEnd).figures(r)
	}
	f.out.Flush()
}

// ExportLossTreeCSV GET /api/oee/export/losses.csv?profile_id=&from=&to= —
// the stops, each as it was, whole.
func (h *OEEExportHandler) ExportLossTreeCSV(c *gin.Context) {
	p, ok := h.losses.profileOf(c, c.Query("profile_id"))
	if !ok {
		return
	}
	ctx := c.Request.Context()
	loc := h.oee.zoneOf(ctx, &p.OrgID)
	from, to, ok := oeeRange(c, loc)
	if !ok {
		return
	}
	events, err := h.losses.events(ctx, p.ID, from, to)
	if err != nil {
		oeeFailed(c, "OEE losses", err)
		return
	}
	f := newOEECSV(c, fileOf("oee_losses", from, to), loc)
	f.word("category", "pillar").moments("start", "end").word("duration", "source", "notes").end()
	for i := range events {
		e := &events[i]
		minutes := e.To.Sub(e.From).Minutes()
		f.text(e.label).word("p_"+e.pillar).moment(&e.From).moment(&e.To).number(&minutes, 1).word(e.source).text(e.notes).end()
	}
	f.out.Flush()
}

// ExportProfilesCSV GET /api/oee/export/profiles.csv — how the OEE of each
// line is worked out.
func (h *OEEExportHandler) ExportProfilesCSV(c *gin.Context) {
	profiles, err := h.oee.profiles(c.Request.Context(), `($1::int IS NULL OR p.org_id = $1) AND `+profilesIn(plantscope.From(c)), middleware.GetOrgFilterForQuery(c))
	if err != nil {
		oeeFailed(c, "OEE profiles", err)
		return
	}
	f := newOEECSV(c, "oee_profiles.csv", time.UTC)
	f.word("id", "line", "description", "area", "enabled", "window", "target", "pph", "respect_shifts", "respect_maintenance",
		"run_tag", "run_from", "run_to", "stops_from", "produced_tag", "good_tag").end()
	yesNo := map[bool]string{true: "yes", false: "no"}
	for i := range profiles {
		p := &profiles[i]
		f.whole(&p.ID).text(p.Name, p.Description, p.AreaName).word(yesNo[p.Enabled]).
			whole(&p.WindowMinutes).number(&p.TargetOEE, -1).number(&p.TargetPiecesPerHour, -1).
			word(yesNo[p.RespectShifts], yesNo[p.RespectMaintenance]).
			whole(p.RunTimeTagID).number(p.RunFrom, -1).number(p.RunTo, -1).word(p.AvailabilityMode).whole(p.ProducedTagID).whole(p.GoodTagID).end()
	}
	f.out.Flush()
}
