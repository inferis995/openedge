package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Export writes the history of some tags to a CSV file or an Excel workbook.
// The file is made whole before the first byte is sent: a failure half way is
// an error, not a file that ends early and looks complete.
//
// @Summary Export the history
// @Description A CSV file or an Excel workbook of the readings as they were stored, or of values calculated over intervals. The workbook also has the period and time zone, the statistics of each tag, the interruptions and a chart. A file that would be too big is refused with the number of rows (422, file_too_big), and so is a period that begins where the readings are no longer kept (422, not_kept: since says from when they are, interval what there is before). lang=it writes CSV as Excel reads it in Italy (semicolon, decimal comma); separator, decimal and times change it. Needs the permission to export data. Two files are made at a time: a third waits 30 seconds, then 503.
// @Tags history
// @Accept json
// @Produce text/csv
// @Produce application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Param X-Organization-ID header int false "Organization"
// @Param tag_ids query string true "Tag ids, separated by commas (up to 200)"
// @Param start query string false "As in /api/history/query"
// @Param end query string false "As in /api/history/query"
// @Param tz query string false "IANA time zone of the times (default: the plant's)"
// @Param format query string false "csv or xlsx"
// @Param interval query string false "15m, 1h, 1d…: calculated values; left out: the readings"
// @Param functions query string false "As in /api/history/query"
// @Param line query string false "linear or step, in place of the tag's own"
// @Param layout query string false "wide (a column per tag) or long (a row per tag and instant)"
// @Param labels query bool false "Names of the states in place of their numbers (default true)"
// @Param separator query string false "comma, semicolon or tab"
// @Param decimal query string false "point or comma"
// @Param times query string false "iso or local"
// @Param lang query string false "it or en"
// @Success 200 {file} file
// @Header 200 {integer} X-Rows "Rows of the file"
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 422 {object} map[string]string
// @Failure 503 {object} map[string]string
// @Router /api/history/export [get]
// @Router /api/history/export [post]
func (h *HistoryHandler) Export(c *gin.Context) {
	a, ok := h.ask(c, history.MaxExportTags)
	if !ok {
		return
	}
	q, err := a.export()
	if err != nil {
		badHistory(c, "bad_request", err)
		return
	}
	ctx := c.Request.Context()
	q.User, _ = middleware.GetUsername(c)
	if a.who.Org > 0 {
		_ = h.db.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, a.who.Org).Scan(&q.Org)
	}

	// One at a time, or two: they are long, and many together would take the
	// memory and the database away from everyone else.
	wait := time.NewTimer(30 * time.Second)
	defer wait.Stop()
	select {
	case h.files <- struct{}{}:
		defer func() { <-h.files }()
	case <-ctx.Done():
		return
	case <-wait.C:
		c.Header("Retry-After", "30")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "other exports are running: try again in a moment", "code": "busy"})
		return
	}

	f, err := os.CreateTemp("", "history-*")
	if err != nil {
		historyFailed(c, "export", err)
		return
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	done, err := h.store.Export(ctx, f, a.tags, q)
	var gone *history.NotKept
	if errors.As(err, &gone) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error(), "code": "not_kept", "since": gone.Since.UnixMilli(), "interval": gone.Interval})
		return
	}
	if err != nil {
		historyFailed(c, "export", err)
		return
	}
	size, err := f.Seek(0, 1)
	if err == nil {
		_, err = f.Seek(0, 0)
	}
	if err != nil {
		historyFailed(c, "export", err)
		return
	}
	ids := make([]int, len(a.tags))
	for i, t := range a.tags {
		ids[i] = t.ID
	}
	audit.Log(c, h.db, audit.Entry{Action: "history.export", Success: true, Details: map[string]interface{}{
		"tag_ids": ids, "start": a.start.UTC().Format(time.RFC3339), "end": a.end.UTC().Format(time.RFC3339), "format": q.Format, "rows": done.Rows,
	}})
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", a.fileName(&q)))
	c.Header("Cache-Control", "no-store")
	c.Header("X-Rows", fmt.Sprint(done.Rows))
	kind := "text/csv; charset=utf-8"
	if q.Format == "xlsx" {
		kind = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	c.DataFromReader(http.StatusOK, size, kind, f, nil)
	if err := c.Err(); err != nil {
		log.Printf("[HISTORY] export: %v", err)
	}
}

// export is the file asked for. lang=it is what Excel reads in Italy, where
// a comma is the decimal sign and columns are separated by semicolons.
func (a *asked) export() (history.ExportQuery, error) {
	var q history.ExportQuery
	base, err := a.query()
	if err != nil {
		return q, err
	}
	q = history.ExportQuery{Query: base, Format: strings.ToLower(a.Format), Layout: a.Layout, Lang: strings.ToLower(a.Lang), Labels: true}
	if a.Labels != nil {
		q.Labels = *a.Labels
	}
	q.Separator, q.Decimal, q.ISO = ',', '.', true
	if q.Lang == "it" {
		q.Separator, q.Decimal, q.ISO, q.BOM = ';', ',', false, true
	}
	for _, o := range []struct {
		name, value string
		set         map[string]func()
	}{
		{"separator", a.Separator, map[string]func(){
			"comma": func() { q.Separator = ',' }, ",": func() { q.Separator = ',' },
			"semicolon": func() { q.Separator = ';' }, ";": func() { q.Separator = ';' },
			"tab": func() { q.Separator = '\t' }, "\t": func() { q.Separator = '\t' },
		}},
		{"decimal", a.Decimal, map[string]func(){
			"point": func() { q.Decimal = '.' }, ".": func() { q.Decimal = '.' },
			"comma": func() { q.Decimal = ',' }, ",": func() { q.Decimal = ',' },
		}},
		{"times", a.Times, map[string]func(){
			"iso": func() { q.ISO = true }, "local": func() { q.ISO = false },
		}},
	} {
		if o.value == "" {
			continue
		}
		set := o.set[o.value]
		if set == nil {
			return q, fmt.Errorf("unknown %s %q", o.name, o.value)
		}
		set()
	}
	if q.Interval.IsZero() && len(q.Functions) > 0 {
		return q, errors.New("functions are calculated over an interval: add one (15m, 1h, 1d)")
	}
	err = q.Check()
	return q, err
}

// fileName says what is in the file, with letters every system accepts.
func (a *asked) fileName(q *history.ExportQuery) string {
	name := "history"
	if q.Lang == "it" {
		name = "storico"
	}
	if len(a.tags) == 1 {
		name = strings.Map(func(r rune) rune {
			switch {
			case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)), r == '-', r == '.':
				return r
			}
			return '_'
		}, a.tags[0].Name)
		name = strings.Trim(name, "._")
		if name == "" || len(name) > 80 {
			name = fmt.Sprintf("tag_%d", a.tags[0].ID)
		}
	}
	const f = "2006-01-02_1504"
	return fmt.Sprintf("%s_%s_%s.%s", name, a.start.In(a.loc).Format(f), a.end.In(a.loc).Format(f), q.Format)
}
