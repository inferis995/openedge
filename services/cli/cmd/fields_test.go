package cmd

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
)

// Every column of a tag a person changes has its flag and its place in the MCP
// tools: a column added to the model is added here, or named as one that is not
// for people.
func TestTagFieldsAreTheModels(t *testing.T) {
	want := models.TagColumnNames("id", "gateway_id", "rev", "created_at",
		"forced_value", "forced_until", "forced_by", "forced_reason", "forced_at")
	var got []string
	for i := range tagFields {
		got = append(got, tagFields[i].name)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("fields %v\nmodel  %v", got, want)
	}
}

// The limits and the values the flags and the tools name are the ones the model
// takes.
func TestTagFieldLimits(t *testing.T) {
	check := func(name string, v interface{}) error {
		tag := models.NewTag(1, "40001", "x", "INT")
		if name == "historize_mode" {
			tag.HistorizeMinIntervalMs = 1000
		}
		raw, _ := json.Marshal(map[string]interface{}{name: v})
		if err := json.Unmarshal(raw, &tag); err != nil {
			return err
		}
		return tag.Validate()
	}
	for i := range tagFields {
		f := &tagFields[i]
		for _, v := range f.enum {
			if err := check(f.name, v); err != nil {
				t.Errorf("%s %q: %v", f.name, v, err)
			}
		}
		for _, v := range f.limit {
			if err := check(f.name, v); err != nil {
				t.Errorf("%s %v: %v", f.name, v, err)
			}
		}
		if f.name == "scaling_cutoff" || len(f.limit) == 0 { // the cut-off is internal/scaling's to check
			continue
		}
		if check(f.name, f.limit[0]-1) == nil {
			t.Errorf("%s: %v is accepted", f.name, f.limit[0]-1)
		}
		if len(f.limit) > 1 && check(f.name, f.limit[1]+1) == nil {
			t.Errorf("%s: %v is accepted", f.name, f.limit[1]+1)
		}
	}
}

func TestFieldFlagsSendOnlyWhatIsGiven(t *testing.T) {
	parse := func(args ...string) (map[string]interface{}, error) {
		fs := pflag.NewFlagSet("t", pflag.ContinueOnError)
		into := fieldFlags(fs, tagFields)
		return into, fs.Parse(args)
	}
	got, err := parse("--historize", "--enabled=false", "--scan-rate-ms", "500", "--stale-after-s", "none", "--write-min", "-5.5",
		"--byte-order", "", "--scaling-table", "0=0; 50=120", "--value-labels", "0=Stopped;1=Running")
	want := map[string]interface{}{"historize": true, "enabled": false, "scan_rate_ms": 500, "stale_after_s": nil, "write_min": -5.5,
		"byte_order": "", "scaling_table": [][2]float64{{0, 0}, {50, 120}}, "value_labels": map[string]string{"0": "Stopped", "1": "Running"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v\ngot  %v\nwant %v", err, got, want)
	}
	for _, bad := range [][]string{{"--scan-rate-ms", "fast"}, {"--scan-rate-ms", "1.5"}, {"--write-max", "NaN"},
		{"--historize=perhaps"}, {"--scaling-table", "0=zero"}, {"--eu-decimals", "none"}} {
		if _, err := parse(bad...); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// What "tags get" writes can be given back to "tags set".
func TestFieldTextIsWhatTheFlagTakes(t *testing.T) {
	tag := models.NewTag(1, "40001", "x", "INT")
	tag.ScalingTable = models.ScalingTable{{Raw: 0, Eu: 0}, {Raw: 50.5, Eu: 1200000}}
	tag.ValueLabels = models.ValueLabels{"0": "Stopped", "1": "Running"}
	raw, _ := json.Marshal(tag)
	var fields map[string]interface{}
	_ = json.Unmarshal(raw, &fields)
	for i := range tagFields {
		f := &tagFields[i]
		text := f.text(fields[f.name])
		v, err := f.parse(text)
		if err != nil {
			t.Errorf("%s: %q: %v", f.name, text, err)
			continue
		}
		got, _ := json.Marshal(v)
		want, _ := json.Marshal(fields[f.name])
		if !bytes.Equal(got, want) {
			t.Errorf("%s: %q is read as %s, not %s", f.name, text, got, want)
		}
	}
}

// Every driver has an example of its connection and of its addresses, and the
// server takes them.
func TestDriverExamples(t *testing.T) {
	note := regexp.MustCompile(` \([^)]*\)`)
	for _, driver := range models.DriverTypes() {
		var c map[string]interface{}
		if err := json.Unmarshal([]byte(connectionExamples[driver]), &c); err != nil {
			t.Errorf("%s: %q: %v", driver, connectionExamples[driver], err)
		} else if err := tagaddr.CheckConnection(driver, c); err != nil {
			t.Errorf("%s: %v", driver, err)
		}
	address:
		for address := range strings.SplitSeq(note.ReplaceAllString(addressExamples[driver], ""), ", ") {
			var err error
			for _, dt := range models.DataTypeNames() {
				tag := models.NewTag(1, address, "x", dt)
				if err = tagaddr.Check(tagaddr.Gateway{Driver: driver}, &tag); err == nil {
					continue address
				}
			}
			t.Errorf("%s: address %q: %v", driver, address, err)
		}
	}
	if len(connectionExamples) != len(models.DriverTypes()) || len(addressExamples) != len(models.DriverTypes()) {
		t.Error("an example for a driver that does not exist")
	}
}

func TestKNXTypesAreTheDrivers(t *testing.T) {
	listed := map[int]bool{}
	for part := range strings.SplitSeq(knxTypes, ", ") {
		var r []int
		for n := range strings.SplitSeq(part, "-") {
			v, err := parseFinite(n)
			if err != nil {
				t.Fatal(err)
			}
			r = append(r, int(v))
		}
		for n := r[0]; n <= r[len(r)-1]; n++ {
			listed[n] = true
		}
	}
	for n := range 300 {
		_, err := knx.ParseDPT(knx.DPT{Main: n, Sub: 1}.String())
		if (err == nil) != listed[n] {
			t.Errorf("type %d: the driver reads it: %v, the texts say: %v", n, err == nil, listed[n])
		}
	}
}

func TestEveryReasonHasItsWords(t *testing.T) {
	for _, r := range models.Reasons {
		if reasonText[r] == "" {
			t.Errorf("%s has no words", r)
		}
	}
	if len(reasonText) != len(models.Reasons) {
		t.Error("words for a reason that does not exist")
	}
}
