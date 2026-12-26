package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The last values, for an agent: quality in words, on the scale of the
// history, and the age, because a good value of last week is not a good value.

// tagValue is a last value as the tools answer it.
type tagValue struct {
	TagID      int         `json:"tag_id"`
	Name       string      `json:"name,omitempty"`
	GatewayID  int         `json:"gateway_id,omitempty"`
	Value      interface{} `json:"value"`
	State      string      `json:"state,omitempty"`
	Unit       string      `json:"unit,omitempty"`
	Quality    string      `json:"quality"`
	Time       string      `json:"time,omitempty"`
	AgeSeconds *int64      `json:"age_seconds,omitempty"`
	Source     string      `json:"source"`
}

func lastValue(s *tagShadow, name, unit string, labels models.ValueLabels, loc *time.Location) tagValue {
	out := tagValue{TagID: s.TagID, Name: name, Unit: unit, Value: s.Value, Quality: "none", Source: s.Source}
	if s.Value != nil {
		out.Quality = qualityWord(s.Quality)
	}
	if v, ok := s.Value.(float64); ok {
		out.Value, out.State = tidy(v), stateName(labels, v)
	}
	if s.TS > 0 {
		age := ageSeconds(s.TS)
		out.Time, out.AgeSeconds = iso(s.TS, loc), &age
	}
	return out
}

func (s *mcpServer) toolTagValue(args map[string]interface{}) (string, error) {
	ctx := context.Background()
	id := intArg(args, "tag_id")
	if ref := (askedArgs(args)).str("tag"); id == 0 && ref != "" {
		var err error
		if id, err = resolveTag(ctx, s.client, ref); err != nil {
			return "", err
		}
	}
	if id == 0 {
		return "", errors.New("tag_id is required (or tag, its name)")
	}
	_, shadow, err := fetchShadow(ctx, s.client, id)
	if err != nil {
		return "", err
	}
	tags, loc, err := describeTags(ctx, s.client, []int{id})
	if err != nil {
		return "", err
	}
	t := tags[id]
	if t == nil {
		return "", fmt.Errorf("tag %d is not there any more", id)
	}
	return marshaled(lastValue(shadow, t.Name, t.Unit, t.ValueLabels, loc))
}

func (s *mcpServer) toolTagValues(gateway int) (string, error) {
	ctx, filter := context.Background(), ""
	if gateway > 0 {
		filter = "?gateway_id=" + strconv.Itoa(gateway)
	}
	var shadows []tagShadow
	if _, err := fetchInto(ctx, s.client, "/api/tags/shadows"+filter, &shadows); err != nil {
		return "", err
	}
	var tags []tagInfo
	if _, err := fetchInto(ctx, s.client, "/api/tags"+filter, &tags); err != nil {
		return "", err
	}
	loc, err := plantZone(ctx, s.client, "")
	if err != nil {
		return "", err
	}
	byID := map[int]*tagInfo{}
	for i := range tags {
		byID[tags[i].ID] = &tags[i]
	}
	out := make([]tagValue, len(shadows))
	for i := range shadows {
		t := byID[shadows[i].TagID]
		if t == nil {
			t = &tagInfo{}
		}
		out[i] = lastValue(&shadows[i], t.name(), t.Unit, t.ValueLabels, loc)
		out[i].GatewayID = t.GatewayID // machines alike have tags of the same name
	}
	return marshaled(out)
}

// marshaled writes JSON with & and < as they are: addresses and commands are
// copied out of it.
func marshaled(v interface{}) (string, error) {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return "", fmt.Errorf("the answer cannot be written: %w", err)
	}
	return strings.TrimSpace(b.String()), nil
}
