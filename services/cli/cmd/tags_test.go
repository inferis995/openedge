package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

type call struct {
	method, path string
	body         map[string]interface{}
}

// plant is a core API of 2300 tags, one in a thousand of which is not good. It
// records what it is asked; answers has the answers that are not the tags'.
func plant(t *testing.T, answers map[string]string) (*httptest.Server, *[]call) {
	t.Helper()
	const tags = 2300
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		c := call{method: r.Method, path: r.URL.RequestURI()}
		_ = json.Unmarshal(raw, &c.body)
		calls = append(calls, c)
		q := r.URL.Query()
		if a, ok := answers[r.Method+" "+r.URL.Path]; ok {
			status, body, _ := strings.Cut(a, " ")
			code, _ := strconv.Atoi(status)
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
			return
		}
		tag := func(id int) models.Tag {
			t := models.NewTag(3, strconv.Itoa(40000+id), fmt.Sprintf("Tag %d", id), "REAL")
			t.ID, t.Rev, t.EuUnit, t.EuDecimals = id, 1, "bar", 1
			return t
		}
		switch r.URL.Path {
		case "/api/tags":
			limit, _ := strconv.Atoi(q.Get("limit"))
			offset, _ := strconv.Atoi(q.Get("offset"))
			w.Header().Set("X-Total-Count", strconv.Itoa(tags))
			page := []models.Tag{}
			for id := offset + 1; id <= min(tags, offset+limit); id++ {
				page = append(page, tag(id))
			}
			_ = json.NewEncoder(w).Encode(page)
		case "/api/sites":
			_, _ = io.WriteString(w, "[]")
		case "/api/tags/shadows":
			out := []string{}
			for id := range strings.SplitSeq(q.Get("ids"), ",") {
				v := `"value":21.3456,"quality":0`
				if strings.HasSuffix(id, "000") {
					v = `"value":null,"quality":2,"reason":"comm_failure"`
				}
				out = append(out, fmt.Sprintf(`{"tag_id":%s,%s,"ts":1766570400000,"source":"live"}`, id, v))
			}
			_, _ = io.WriteString(w, "["+strings.Join(out, ",")+"]")
		default:
			if id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/tags/")); err == nil {
				_ = json.NewEncoder(w).Encode(tag(id))
				return
			}
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestTagCommandsSendWhatTheAPIReads(t *testing.T) {
	type m = map[string]interface{}
	for _, c := range []struct {
		args string
		want call
	}{
		{"list --gateway 3 -q press --disabled --limit 5 --offset 10", call{"GET", "/api/tags?enabled=false&gateway_id=3&limit=5&offset=10&q=press", nil}},
		{"list --driver S7 --historized --with-alarms --in-alarm", call{"GET", "/api/tags?alarms=true&driver_type=S7&historize=true&in_alarm=true&limit=100", nil}},
		{"list --forced --type REAL --ids", call{"GET", "/api/tags?data_type=REAL&forced=true&limit=100", nil}},
		{"create --gateway 3 --alias P --code 40001 --data-type INT --historize", call{"POST", "/api/tags",
			m{"gateway_id": 3.0, "alias": "P", "code": "40001", "data_type": "INT", "historize": true}}},
		{"set 12 --scan-rate-ms none --rev 4", call{"PUT", "/api/tags/12", m{"scan_rate_ms": nil, "rev": 4.0}}},
		{"set 12 13 --write-access admin", call{"PUT", "/api/tags/bulk", m{"ids": []interface{}{12.0, 13.0}, "set": m{"write_access": "admin"}}}},
		{"disable 12 13", call{"PUT", "/api/tags/bulk", m{"ids": []interface{}{12.0, 13.0}, "set": m{"enabled": false}}}},
		{"enable 12", call{"PUT", "/api/tags/12", m{"enabled": true}}},
		{"delete 12 13 --force", call{"POST", "/api/tags/bulk-delete", m{"ids": []interface{}{12.0, 13.0}, "force": true}}},
		{"revisions 12", call{"GET", "/api/tags/12/revisions?limit=20", nil}},
		{"restore 12 3", call{"POST", "/api/tags/12/revisions/3/restore", nil}},
		{"force 12 21.5 --reason probe --minutes 60", call{"PUT", "/api/tags/12/force", m{"value": 21.5, "reason": "probe", "minutes": 60.0}}},
		{"unforce 12", call{"DELETE", "/api/tags/12/force", nil}},
		{"write 12 -- -5", call{"POST", "/api/tags/12/write", m{"value": -5.0}}},
		{"write 12 true", call{"POST", "/api/tags/12/write", m{"value": true}}},
		{"release 12", call{"POST", "/api/tags/12/release", m{}}},
		{"export 3 --template", call{"GET", "/api/tags/import/template?gateway_id=3&format=csv&lang=en", nil}},
	} {
		srv, calls := plant(t, map[string]string{
			"GET /api/tags/12/revisions":    `200 [{"rev":2,"action":"updated","at":"2026-12-24T10:00:00Z","username":"a","source":"cli","changes":[{"field":"alias","old":"x","new":"y"}]}]`,
			"POST /api/tags/12/write":       `200 {"confirmed":true,"message":"ok"}`,
			"POST /api/tags/12/release":     `200 {"confirmed":true,"message":"ok"}`,
			"GET /api/tags/import/template": "200 Name;Address;Type\n",
			"POST /api/tags/bulk-delete":    `200 {"deleted":[12,13],"in_use":[],"held":[]}`,
		})
		run(t, append([]string{"--url", srv.URL, "--token", "tok", "tags"}, strings.Fields(c.args)...)...)
		if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0], c.want) {
			t.Errorf("%s:\ngot  %v\nwant %v", c.args, *calls, c.want)
		}
	}
}

func TestTypedValue(t *testing.T) {
	for in, want := range map[string]string{"21.5": "21.5", "-3": "-3", "9223372036854775807": "9223372036854775807", "true": "true", "FALSE": "false",
		"Start": `"Start"`, "12 bar": `"12 bar"`, "007": `"007"`, "": `""`} {
		got, _ := json.Marshal(typedValue(in))
		if string(got) != want {
			t.Errorf("%q is sent as %s, want %s", in, got, want)
		}
	}
}

func TestWriteOutcome(t *testing.T) {
	refused := func(code int, body string) error { return &api.StatusError{Code: code, Body: body} }
	for _, c := range []struct {
		raw  string
		err  error
		exit int
		text string
	}{
		{`{"confirmed":true,"read_back":50,"took_ms":120,"message":"written at priority 10 and read back"}`, nil, 0,
			"written at priority 10 and read back (the device has 50) in 120 ms"},
		{`{"confirmed":false,"code":"not_confirmed","message":"not confirmed by the gateway within 20s"}`, nil, exitNotConfirmed,
			"Sent, not confirmed by the gateway within 20s"},
		{"", refused(409, `{"confirmed":false,"code":"write_failed","read_back":3,"message":"the device did not take the value","error":"the device did not take the value"}`),
			exitNotWritten, "Not written: the device did not take the value (the device has 3)"},
		{"", refused(400, `{"error":"500 is out of range: 0 to 100","code":"invalid_value"}`), exitNotWritten, "Not written: 500 is out of range: 0 to 100"},
		{"", refused(403, `{"error":"Missing permission"}`), exitNotWritten, "Not written: Missing permission"},
		{"", refused(404, `{"error":"Tag not found"}`), 1, "API error 404: Tag not found"},
		{"", errors.New("no network"), 1, "no network"},
	} {
		if _, text, exit := writeOutcome([]byte(c.raw), c.err); exit != c.exit || text != c.text {
			t.Errorf("%s %v: %d %q", c.raw, c.err, exit, text)
		}
	}
}

func TestValuesInWords(t *testing.T) {
	srv, calls := plant(t, nil)
	c := api.New(srv.URL, "tok", 1)
	page, total, err := filteredValues(c, &tagFilter{limit: 2, offset: 998}, false)
	if err != nil || total != 2300 || len(page) != 2 {
		t.Fatalf("%v, %d of %d", err, len(page), total)
	}
	if v := page[0]; v.text() != "21.3 bar" || whyText(v.Quality, v.Reason) != "good" || v.Time == nil {
		t.Errorf("a good value: %q %+v", v.text(), v)
	}
	if v := page[1]; v.TagID != 1000 || v.text() != "-" || whyText(v.Quality, v.Reason) != "bad: the device does not answer" {
		t.Errorf("a bad value: %q %+v", v.text(), v)
	}

	// Those not good are looked for on every page, not only the first.
	*calls = nil
	bad, total, err := filteredValues(c, &tagFilter{limit: 1, offset: 1}, true)
	if err != nil || total != 2 || len(bad) != 1 || bad[0].TagID != 2000 {
		t.Errorf("not good: %v, %d, %+v", err, total, bad)
	}
	for _, call := range *calls {
		if ids := strings.Count(call.path, ","); ids >= valuesPerRequest {
			t.Errorf("%d ids in one address", ids+1)
		}
	}

	for _, v := range []struct {
		value, unit string
		labels      models.ValueLabels
		want        string
	}{{"true", "", models.ValueLabels{"1": "Running"}, "Running (true)"}, {"2", "", models.ValueLabels{"2": "Fault"}, "Fault (2)"},
		{`"batch A"`, "", nil, "batch A"}, {"9223372036854775807", "", nil, "9223372036854775807"}} {
		tag := models.NewTag(3, "x", "x", "INT")
		tag.ID, tag.ValueLabels = 7, v.labels
		srv, _ := plant(t, map[string]string{"GET /api/tags/shadows": `200 [{"tag_id":7,"value":` + v.value + `,"quality":0,"source":"live"}]`})
		got, err := currentValues(api.New(srv.URL, "tok", 1), []models.Tag{tag})
		if err != nil || len(got) != 1 || got[0].text() != v.want {
			t.Errorf("%s: %v %+v", v.value, err, got)
		}
	}
}

func TestRevisionShown(t *testing.T) {
	r := tagRevision{Changes: []tagChange{{"forced_value", json.RawMessage(`null`), json.RawMessage(`"21.5"`)},
		{"forced_by", json.RawMessage(`""`), json.RawMessage(`"ada"`)},
		{"forced_until", json.RawMessage(`null`), json.RawMessage(`"2026-12-24T16:40:12.10771+00:00"`)}}}
	at := time.Date(2026, 12, 24, 16, 40, 12, 0, time.UTC).Local().Format(time.DateTime)
	if got, want := r.text(), `forced_value: none → "21.5", forced_until: none → `+at; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestTagShown(t *testing.T) {
	until := time.Now().Add(time.Hour)
	value := "20"
	tag := models.NewTag(3, "40001", "Pressure", "INT")
	tag.ID, tag.Rev, tag.ForcedValue, tag.ForcedUntil, tag.ForcedBy, tag.ForcedReason = 12, 4, &value, &until, "ada", "probe replaced"
	var b strings.Builder
	writeTag(&b, &tagWithValue{Tag: tag, Current: &tagNow{Value: json.RawMessage("20"), Unit: "bar", Quality: "good", Reason: "manual"}})
	for _, want := range []string{"Pressure (id 12, gateway 3, revision 4)", "20 bar", "good: a person forced this value",
		"20 by ada, until", "probe replaced", "scan-rate-ms", "none"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("%q is missing from\n%s", want, b.String())
		}
	}
}

func TestAnomalies(t *testing.T) {
	core := newHistoryCore(t)
	answer := ""
	core.reply["/api/aiops/anomalies"] = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) }
	answer = `{"tag_id":1,"tag_alias":"temperatura","unit":"°C","method":"hours","window_hours":72,"intervals":70,"status":"ok","note":"70 hours compared",
		"baseline":{"start":"2026-12-07T10:00:00+01:00","end":"2026-12-21T10:00:00+01:00","intervals":336,
			"usual":{"average":{"median":20.25,"spread":0.5},"max":{"median":22,"spread":0}}},
		"anomalies":[{"bucket":"2026-12-24T10:00:00+01:00","statistic":"average","value":31.5,"usual":20.25,"z_score":22.5,"direction":"high"},
			{"bucket":"2026-12-24T11:00:00+01:00","statistic":"max","value":21,"usual":22,"z_score":null,"direction":"low"}]}`
	out, err := try(t, newAnomaliesCmd(), "--tag", "temperatura", "--window", "72", "--baseline", "14")
	if err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura (tag 1): 70 hours compared with 336 before", "Usual average of an hour: 20.25 °C, give or take 0.5",
		"2026-12-24T10:00:00+01:00  average  31.5  20.25  22.5  high", "2026-12-24T11:00:00+01:00  max  21  22  -  low")
	if q := core.last("/api/aiops/anomalies"); q.Get("tag_id") != "1" || q.Get("window_hours") != "72" || q.Get("baseline_days") != "14" {
		t.Errorf("asked %v", q)
	}

	// No anomalies says that nothing happened only when there was something to compare.
	answer = `{"tag_id":1,"tag_alias":"temperatura","status":"not_enough_data","anomalies":[],"note":"Not enough hours before the window."}`
	if out, err = try(t, newAnomaliesCmd(), "--tag", "1"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "temperatura (tag 1): Not enough hours before the window.")
	if strings.Contains(out, "ordinary") {
		t.Errorf("not known passes for nothing wrong:\n%s", out)
	}
	answer = `{"tag_id":1,"tag_alias":"temperatura","status":"ok","intervals":1,"anomalies":[]}`
	if out, err = try(t, newAnomaliesCmd(), "--tag", "1"); err != nil {
		t.Fatal(err)
	}
	wants(t, out, "1 hour compared", "Nothing out of the ordinary.")
}

func TestDigest(t *testing.T) {
	var d alarmDigest
	if err := json.Unmarshal([]byte(`{"period_hours":24,"total_fired":1200,"still_active":1,"cleared":1199,"by_severity":{"critical":1200},"truncated":true,
		"alarms":[{"severity":"critical","tag_alias":"kWh","alarm_type":"high","value_at_trigger":5000000,"trigger_time":"2026-12-24T10:00:00Z",
			"status":"cleared","clear_time":"2026-12-24T10:30:00Z","message":"too much"}]}`), &d); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	printDigest(&b, &d)
	wants(t, b.String(), "Last 24 hours: 1200 alarms, 1 still active, 1199 cleared (critical 1200, warning 0, info 0)",
		"kWh  high  5000000  cleared  30 min  too much", "Only the last 1 of them")
}
