package tagsheet

import (
	"slices"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// What the platform refuses of a tag names the setting, with a code and the
// limits the web interface has a sentence for; the setting is one of the
// tag's, as the API and the sheet write it.
func TestARefusalNamesTheSetting(t *testing.T) {
	type refusal struct {
		field, code string
		limits      []float64
	}
	for body, want := range map[string]refusal{
		`{"alias":""}`:        {"alias", "required", nil},
		`{"alias":"a\tb"}`:    {"alias", "control_character", nil},
		`{"code":""}`:         {"code", "required", nil},
		`{"data_type":"BOH"}`: {"data_type", "bad_choice", nil},
		`{"scan_rate_ms":10}`: {"scan_rate_ms", "out_of_range", []float64{50, 86400000}},
		`{"stale_after_s":0}`: {"stale_after_s", "out_of_range", []float64{1, 31622400}},
		`{"value_labels":{"0":"` + strings.Repeat("à", 101) + `"}}`: {"value_labels", "too_long", []float64{100}},
		`{"eu_decimals":11}`:      {"eu_decimals", "out_of_range", []float64{0, 10}},
		`{"publish_deadband":-1}`: {"publish_deadband", "negative", nil},
		`{"write_access":"x"}`:    {"write_access", "bad_choice", nil},
		`{"eu_unit":"una unità di misura più lunga di trentadue"}`:                            {"eu_unit", "too_long", []float64{32}},
		`{"write_min":5,"write_max":1}`:                                                       {"write_max", "not_above", nil},
		`{"raw_fault_low":5,"raw_fault_high":1}`:                                              {"raw_fault_high", "not_above", nil},
		`{"historize_mode":"x"}`:                                                              {"historize_mode", "bad_choice", nil},
		`{"historize_mode":"interval"}`:                                                       {"historize_min_interval_ms", "required", nil},
		`{"trend_line":"x"}`:                                                                  {"trend_line", "bad_choice", nil},
		`{"scaling_enabled":true,"scaling_mode":"x"}`:                                         {"scaling_mode", "bad_choice", nil},
		`{"scaling_enabled":true,"scaling_raw_min":4,"scaling_raw_max":4}`:                    {"scaling_raw_max", "empty_range", nil},
		`{"scaling_enabled":true,"scaling_mode":"table","scaling_table":[[1,1]]}`:             {"scaling_table", "invalid", nil},
		`{"scaling_enabled":true,"scaling_mode":"sqrt","scaling_cutoff":101}`:                 {"scaling_cutoff", "out_of_range", []float64{0, 100}},
		`{"scaling_enabled":true,"scaling_raw_max":10,"scaling_eu_min":1,"scaling_eu_max":1}`: {"scaling_eu_max", "empty_range", nil},
	} {
		tag := models.NewTag(1, "DB1.DBD0", "Livello", "REAL")
		if _, err := tagstore.Merge(&tag, []byte(body)); err != nil {
			t.Errorf("%s: %v", body, err)
			continue
		}
		err := tagstore.Check(&tag)
		if err == nil {
			t.Errorf("%s accepted", body)
			continue
		}
		p := Refusal(7, err)
		var limits []float64
		for _, l := range []*float64{p.Min, p.Max} {
			if l != nil {
				limits = append(limits, *l)
			}
		}
		if p.Line != 7 || string(p.Field) != want.field || p.Code != want.code || !slices.Equal(limits, want.limits) || p.Value != err.Error() {
			t.Errorf("%s: %+v (limits %v), want %+v", body, p, limits, want)
		}
		if !slices.Contains(models.TagColumnNames(), want.field) {
			t.Errorf("%s is not a setting of a tag", want.field)
		}
	}
}
