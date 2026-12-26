package handlers

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// testTagDays is how far back a tag is looked at.
const testTagDays = 7

// TagTestResult says, before a profile is saved, whether a tag can tell when
// the line runs (role "running") or how many pieces it makes ("counter"),
// from what it did in the last days.
type TagTestResult struct {
	TagID    int    `json:"tag_id"`
	Alias    string `json:"alias"`
	Code     string `json:"code"`
	DataType string `json:"data_type"`
	Unit     string `json:"unit"`

	From         time.Time       `json:"from"`
	To           time.Time       `json:"to"`
	SamplesCount int64           `json:"samples_count"` // good readings
	CurrentValue *history.Number `json:"current_value"` // null: the last reading was bad, or there is none
	CurrentAt    *time.Time      `json:"current_at"`
	MinValue     history.Number  `json:"min_value"`
	MaxValue     history.Number  `json:"max_value"`
	// Coverage is how much of the time the value was known, in percent.
	Coverage history.Number `json:"coverage"`
	// Increase is how much the counter went up, resets included; RunPercent
	// how much of the known time the line ran.
	Increase   *history.Number `json:"increase,omitempty"`
	RunPercent *history.Number `json:"run_percent,omitempty"`

	// Warnings: no_data, text, never_running, never_stopped, not_counting.
	Warnings []string `json:"warnings"`
	OK       bool     `json:"ok"`
}

// TestTag GET /api/oee/test-tag/:id?role=running|counter[&run_from=][&run_to=].
func (h *OEEHandler) TestTag(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag id"})
		return
	}
	role := c.DefaultQuery("role", "counter")
	if role != "running" && role != "counter" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "role must be running or counter"})
		return
	}
	var cfg oeeConfig
	for name, to := range map[string]**float64{"run_from": &cfg.RunFrom, "run_to": &cfg.RunTo} {
		raw := c.Query(name)
		if raw == "" {
			continue
		}
		v, perr := strconv.ParseFloat(raw, 64)
		if perr != nil || math.IsNaN(v) {
			c.JSON(http.StatusBadRequest, gin.H{"error": name + " must be a number"})
			return
		}
		*to = &v
	}

	who, ok := historyCaller(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	tags, _, err := h.store.Tags(ctx, who, []int{id})
	if err != nil {
		oeeFailed(c, "reading the tag", err)
		return
	}
	if len(tags) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
		return
	}
	tag := tags[0]
	now := time.Now().In(h.zone(ctx, tag.OrgID))
	out := TagTestResult{
		TagID: tag.ID, Alias: tag.Name, Code: tag.Code, DataType: tag.DataType, Unit: tag.Unit,
		From: now.AddDate(0, 0, -testTagDays), To: now, Warnings: []string{},
	}
	var in map[int]history.Band
	if role == "running" {
		tag.Line = history.Step
		in = map[int]history.Band{tag.ID: cfg.running()}
	}
	b, err := h.store.Windows(ctx, tags, []history.Window{{From: out.From, To: now}}, in)
	if err != nil {
		oeeFailed(c, "reading the history of the tag", err)
		return
	}
	spans, err := h.store.Spans(ctx, tags)
	if err != nil {
		oeeFailed(c, "reading the history of the tag", err)
		return
	}
	if last := spans[0].Last; last != nil {
		at := time.UnixMilli(last.Time).In(now.Location())
		out.CurrentAt = &at
		if last.Quality != history.Bad {
			out.CurrentValue = &last.Value
		}
	}
	out.judge(role, tag, &b[0][0])
	c.JSON(http.StatusOK, out)
}

// judge fills in the figures and says what is wrong with the tag.
func (r *TagTestResult) judge(role string, tag *history.Tag, b *history.Bucket) {
	r.SamplesCount = b.Count
	r.MinValue, r.MaxValue = history.Number(history.Min.Of(b)), history.Number(history.Max.Of(b))
	r.Coverage = history.Number(100 * float64(b.GoodMs) / float64(b.End-b.Start))
	warn := func(code string) { r.Warnings = append(r.Warnings, code) }
	switch {
	case tag.Text():
		warn("text")
		return
	case b.GoodMs == 0:
		warn("no_data")
		return
	}
	if role == "running" {
		run := history.Number(100 * float64(b.InMs) / float64(b.GoodMs))
		r.RunPercent = &run
		r.OK = b.InMs > 0
		switch b.InMs {
		case 0:
			warn("never_running")
		case b.GoodMs:
			warn("never_stopped")
		}
		return
	}
	up := history.Number(history.Increase.Of(b))
	r.Increase = &up
	if r.OK = up > 0; !r.OK {
		warn("not_counting")
	}
}
