package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// What the commands and the MCP tools share to read tags and their values, and
// to say what became of a write.

// reasonText says why a value is not good, for each of models.Reasons.
var reasonText = map[string]string{
	models.ReasonComm:      "the device does not answer",
	models.ReasonDevice:    "the device refuses this point, or says its value is not valid",
	models.ReasonSensor:    "the reading cannot come from a working sensor",
	models.ReasonRange:     "the reading is beyond the configured range, the value is held at its end",
	models.ReasonConfig:    "the address or the type of the tag is wrong for the device",
	models.ReasonStale:     "the source has been silent for longer than allowed",
	models.ReasonNoData:    "nothing has arrived yet",
	models.ReasonDisabled:  "the tag or its gateway is switched off",
	models.ReasonManual:    "a person forced this value",
	models.ReasonSimulated: "the value is generated, there is no device",
	models.ReasonInput:     "it is calculated from values that are not good",
}

// whyText is a quality and its reason in one sentence.
func whyText(quality, reason string) string {
	if reason == "" {
		return quality
	}
	if why := reasonText[reason]; why != "" {
		return quality + ": " + why
	}
	return quality + ": " + reason
}

// tagFilter selects tags, a page at a time.
type tagFilter struct {
	gateway, area    int
	search, dataType string
	driver           string
	is               map[string]bool // enabled, forced, historize, alarms, in_alarm: yes or no; not there for both
	limit, offset    int
}

func (f *tagFilter) path() string {
	q := url.Values{}
	for name, v := range map[string]int{"gateway_id": f.gateway, "area_id": f.area, "offset": f.offset} {
		if v > 0 {
			q.Set(name, strconv.Itoa(v))
		}
	}
	for name, v := range map[string]string{"q": f.search, "data_type": f.dataType, "driver_type": f.driver} {
		if v != "" {
			q.Set(name, v)
		}
	}
	for name, v := range f.is {
		q.Set(name, strconv.FormatBool(v))
	}
	q.Set("limit", strconv.Itoa(f.limit))
	return "/api/tags?" + q.Encode()
}

// listTags is one page of the tags a filter selects, and how many there are on
// all of them.
func listTags(c *api.Client, f *tagFilter) ([]models.Tag, int, error) {
	data, total, err := c.GetPage(f.path())
	if err != nil {
		return nil, 0, err
	}
	var tags []models.Tag
	if err := json.Unmarshal(data, &tags); err != nil {
		return nil, 0, fmt.Errorf("unexpected answer: %w", err)
	}
	return tags, total, nil
}

func getTag(c *api.Client, id int) (models.Tag, error) {
	var t models.Tag
	err := c.Get(fmt.Sprintf("/api/tags/%d", id), &t)
	return t, err
}

// tagNow is the current value of a tag, in the terms a person reads.
type tagNow struct {
	TagID     int             `json:"tag_id"`
	Alias     string          `json:"alias"`
	GatewayID int             `json:"gateway_id"`
	Value     json.RawMessage `json:"value"`
	Unit      string          `json:"eu_unit,omitempty"`
	Label     string          `json:"label,omitempty"`
	Quality   string          `json:"quality"`
	Reason    string          `json:"reason,omitempty"`
	Why       string          `json:"why,omitempty"`
	Time      *time.Time      `json:"time,omitempty"`
	Age       *int64          `json:"age_seconds,omitempty"`
	Source    string          `json:"source"`

	decimals int
}

// text is the value as a screen shows it.
func (v *tagNow) text() string {
	s := strings.Trim(string(v.Value), `"`)
	if v.Label != "" {
		return v.Label + " (" + s + ")"
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && strings.ContainsAny(s, ".eE") {
		s = strconv.FormatFloat(f, 'f', v.decimals, 64)
	}
	switch s {
	case "", "null":
		return "-"
	}
	return strings.TrimSpace(s + " " + v.Unit)
}

// valuesPerRequest keeps the list of ids within what a proxy lets through in an
// address.
const valuesPerRequest = 500

// tagShadow is a current value as the API answers it.
type tagShadow struct {
	TagID   int             `json:"tag_id"`
	Value   json.RawMessage `json:"value"`
	Quality int             `json:"quality"`
	Reason  string          `json:"reason"`
	Ts      int64           `json:"ts"` // epoch ms, 0: none
	Source  string          `json:"source"`
}

// currentValues reads the current value of each tag.
func currentValues(c *api.Client, tags []models.Tag) ([]tagNow, error) {
	byID := make(map[int]tagShadow, len(tags))
	for from := 0; from < len(tags); from += valuesPerRequest {
		var ids []string
		for i := from; i < min(from+valuesPerRequest, len(tags)); i++ {
			ids = append(ids, strconv.Itoa(tags[i].ID))
		}
		var page []tagShadow
		if err := c.Get("/api/tags/shadows?ids="+strings.Join(ids, ","), &page); err != nil {
			return nil, err
		}
		for _, s := range page {
			byID[s.TagID] = s
		}
	}
	out := make([]tagNow, 0, len(tags))
	for i := range tags {
		t := &tags[i]
		s, ok := byID[t.ID]
		if !ok {
			continue // deleted in the meantime
		}
		v := tagNow{TagID: t.ID, Alias: t.Alias, GatewayID: t.GatewayID, Value: s.Value, Unit: t.EuUnit, Source: s.Source,
			Quality: qualityWord(s.Quality), Reason: s.Reason, Why: reasonText[s.Reason], decimals: t.EuDecimals}
		key := string(s.Value)
		switch key {
		case "true":
			key = "1"
		case "false":
			key = "0"
		}
		v.Label = t.ValueLabels[key]
		if s.Ts > 0 {
			at := time.UnixMilli(s.Ts)
			age := ageSeconds(s.Ts)
			v.Time, v.Age = &at, &age
		}
		out = append(out, v)
	}
	return out, nil
}

// maxNamedTags bounds the tags asked for one by one.
const maxNamedTags = 200

// namedValues is the current value of the tags with these ids.
func namedValues(c *api.Client, ids []int) ([]tagNow, error) {
	if len(ids) > maxNamedTags {
		return nil, fmt.Errorf("at most %d tags by id: for more, choose them with a filter", maxNamedTags)
	}
	tags := make([]models.Tag, 0, len(ids))
	for _, id := range ids {
		t, err := getTag(c, id)
		if err != nil {
			return nil, fmt.Errorf("tag %d: %w", id, err)
		}
		tags = append(tags, t)
	}
	return currentValues(c, tags)
}

// filteredValues is the current value of a page of the tags a filter selects,
// and how many tags there are. With notGood it reads all of them and keeps
// those whose value is not good: the page and the number are of those.
func filteredValues(c *api.Client, f *tagFilter, notGood bool) ([]tagNow, int, error) {
	if !notGood {
		tags, total, err := listTags(c, f)
		if err != nil {
			return nil, 0, err
		}
		values, err := currentValues(c, tags)
		return values, total, err
	}
	all, page := []tagNow{}, *f
	page.limit, page.offset = 1000, 0
	for {
		tags, total, err := listTags(c, &page)
		if err != nil {
			return nil, 0, err
		}
		values, err := currentValues(c, tags)
		if err != nil {
			return nil, 0, err
		}
		all = append(all, slices.DeleteFunc(values, func(v tagNow) bool { return v.Quality == "good" })...)
		page.offset += len(tags)
		if len(tags) == 0 || page.offset >= total {
			break
		}
	}
	from := min(f.offset, len(all))
	return all[from:min(from+f.limit, len(all))], len(all), nil
}

// The exit codes of a write, for scripts, besides those of every command
// (root.go): no network, no login and no such tag are exitFailed.
const (
	exitNotConfirmed = 3
	exitNotWritten   = 4
)

// writeOutcome reads the answer to a write: the answer itself, what became of
// the write in words, and the exit code that says it.
func writeOutcome(raw []byte, err error) (answer []byte, text string, exit int) {
	var a struct {
		Confirmed bool            `json:"confirmed"`
		ReadBack  json.RawMessage `json:"read_back"`
		TookMs    int64           `json:"took_ms"`
		Message   string          `json:"message"`
		Error     string          `json:"error"`
	}
	var refused *api.StatusError
	if err != nil {
		if !errors.As(err, &refused) {
			return nil, err.Error(), exitFailed
		}
		raw = []byte(refused.Body)
	}
	if json.Unmarshal(raw, &a) != nil {
		a.Message = string(raw)
	}
	if a.Message == "" {
		a.Message = a.Error
	}
	switch {
	case refused != nil:
		switch refused.Code {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable:
			text, exit = "Not written: "+a.Message, exitNotWritten
		default:
			return raw, err.Error(), exitFailed
		}
	case a.Confirmed:
		text = a.Message
	default:
		text, exit = "Sent, "+a.Message, exitNotConfirmed
	}
	if len(a.ReadBack) > 0 {
		text += fmt.Sprintf(" (the device has %s)", a.ReadBack)
	}
	if exit == 0 && a.TookMs > 0 {
		text += fmt.Sprintf(" in %d ms", a.TookMs)
	}
	return raw, text, exit
}
