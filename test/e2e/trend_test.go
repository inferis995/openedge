//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// What the trend chart asks for, against the assembled stack: a chart with no
// data looks the same as a plant with no data, so a break between the page,
// the API and the historian does not look like a failure.

type historySeries struct {
	Series []struct {
		ID      int                   `json:"id"`
		Mode    string                `json:"mode"`
		Times   []int64               `json:"times"`
		Columns map[string][]*float64 `json:"columns"`
		Before  *struct {
			Value *float64 `json:"value"`
		} `json:"before"`
	} `json:"series"`
}

// values are those of the only series of an answer.
func (h historySeries) values() []*float64 {
	if len(h.Series) == 0 {
		return nil
	}
	return h.Series[0].Columns["value"]
}

func historyQuery(t *testing.T, c *apiClient, body interface{}) (int, []byte) {
	t.Helper()
	return c.do(http.MethodPost, "/api/history/query", body)
}

// The path the page actually walks: publish a value, then ask for it the way
// the chart does.
func TestTrendReturnsTheSeries(t *testing.T) {
	admin, _ := adminSession(t)
	fx := newFixture(t, admin)
	org := &apiClient{t: t, token: admin.token, orgID: fmt.Sprintf("%d", fx.org.ID)}

	mqtt := mqttConnect(t, "e2e-trend-"+uniqueSuffix())
	// The payload shape the historian actually reads. Sending {value, quality,
	// timestamp} instead produced an empty series and looked like a broken
	// endpoint; see TestPublishedValueIsHistorised, which is the shape of
	// record here.
	want := 42.5
	publish(t, mqtt, fx.dataTopic, map[string]interface{}{
		"tag_id": fx.tagID,
		"org_id": fx.org.ID,
		"v":      want,
		"ts":     time.Now().UnixMilli(),
		"q":      0,
	})

	body := map[string]interface{}{
		"tag_ids": []int{fx.tagID},
		"start":   time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339),
		"end":     time.Now().Add(30 * time.Second).UTC().Format(time.RFC3339),
	}

	// Poll rather than sleep: the historian persists on its own schedule, and a
	// fixed wait is either flaky or slow.
	var status int
	var raw []byte
	deadline := time.Now().Add(30 * time.Second)
	for {
		status, raw = historyQuery(t, org, body)
		if status == http.StatusOK && strings.Contains(string(raw), "42.5") {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	if status != http.StatusOK {
		t.Fatalf("the endpoint the trend page calls answered %d — %s", status, truncate(raw))
	}

	var got historySeries
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode: %v — %s", err, truncate(raw))
	}
	if len(got.Series) != 1 || got.Series[0].ID != fx.tagID {
		t.Fatalf("not the series of tag %d: %s", fx.tagID, truncate(raw))
	}
	// Not necessarily the last: no driver runs for this gateway, and when the
	// driver manager reports it the historian ends the series with a gap.
	if !slices.ContainsFunc(got.values(), func(v *float64) bool { return v != nil && *v == want }) {
		t.Fatalf("the published value is not in the series: %s", truncate(raw))
	}
}

// A list of ids is not a reason to trust them. One tag from another tenant
// among your own must be refused like any other.
func TestTrendRefusesAnotherTenantsTag(t *testing.T) {
	admin, _ := adminSession(t)
	mine := newFixture(t, admin)
	theirs := newFixture(t, admin)

	orgAdmin := createOrgAdmin(t, admin, mine.org.ID,
		"trend-"+uniqueSuffix(), "trend-password-1234")
	orgAdmin.orgID = fmt.Sprintf("%d", mine.org.ID)

	// The org admin can read their own tag.
	if status, raw := historyQuery(t, orgAdmin, map[string]interface{}{
		"tag_ids": []int{mine.tagID},
		"start":   time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		"end":     time.Now().UTC().Format(time.RFC3339),
	}); status != http.StatusOK {
		t.Fatalf("an org admin was refused their own tag: %d — %s", status, truncate(raw))
	}

	// The same request with one foreign id mixed in must be refused entirely,
	// not answered with the tags that happen to be theirs.
	status, raw := historyQuery(t, orgAdmin, map[string]interface{}{
		"tag_ids": []int{mine.tagID, theirs.tagID},
		"start":   time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		"end":     time.Now().UTC().Format(time.RFC3339),
	})
	if status == http.StatusOK {
		t.Fatalf("a batch containing another organisation's tag was answered: %s", truncate(raw))
	}
	if status != http.StatusForbidden && status != http.StatusNotFound {
		t.Errorf("want 403 or 404 for a foreign tag, got %d — %s", status, truncate(raw))
	}
}

func TestTrendValidatesItsInput(t *testing.T) {
	admin, _ := adminSession(t)
	fx := newFixture(t, admin)
	org := &apiClient{t: t, token: admin.token, orgID: fmt.Sprintf("%d", fx.org.ID)}

	now := time.Now().UTC().Format(time.RFC3339)
	hourAgo := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)

	// A huge id list would become a query per id.
	many := make([]int, 200)
	for i := range many {
		many[i] = fx.tagID
	}

	cases := []struct {
		name string
		body map[string]interface{}
	}{
		{"no tags", map[string]interface{}{"tag_ids": []int{}, "start": hourAgo, "end": now}},
		{"too many tags", map[string]interface{}{"tag_ids": many, "start": hourAgo, "end": now}},
		{"end before start", map[string]interface{}{"tag_ids": []int{fx.tagID}, "start": now, "end": hourAgo}},
		{"unparseable start", map[string]interface{}{"tag_ids": []int{fx.tagID}, "start": "the other day", "end": now}},
		{"a function that is not one", map[string]interface{}{
			"tag_ids": []int{fx.tagID}, "start": hourAgo, "end": now, "functions": []string{"count(*); DROP TABLE tag_history"}}},
		{"a field that is not one", map[string]interface{}{
			"tag_ids": []int{fx.tagID}, "start": hourAgo, "end": now, "agg": "max"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := historyQuery(t, org, tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("want 400, got %d — %s", status, truncate(raw))
			}
		})
	}
}

// The chart asks for as many values as it has pixels. With more readings than
// it can draw, each value is an interval with its min and max, so that a spike
// still shows; with fewer, the readings come back as they are.
func TestTrendFitsTheChartAndKeepsTheExtremes(t *testing.T) {
	admin, _ := adminSession(t)
	fx := newFixture(t, admin)
	org := &apiClient{t: t, token: admin.token, orgID: fmt.Sprintf("%d", fx.org.ID)}
	mq := mqttConnect(t, "e2e-trend-points-"+uniqueSuffix())

	// 600 readings a second apart, one of them a spike: more than the 500 any
	// chart is given as they are.
	const readings = 600
	start := time.Now().Add(-11 * time.Minute).Truncate(time.Minute)
	for i := 0; i < readings; i++ {
		v := 10.0 + float64(i%3)*0.1 // changes every sample: the historian keeps them all
		if i == readings/2 {
			v = 99
		}
		publish(t, mq, fx.dataTopic, map[string]interface{}{
			"tag_id": fx.tagID, "org_id": fx.org.ID, "v": v,
			"ts": start.Add(time.Duration(i) * time.Second).UnixMilli(), "q": 0,
		})
	}

	ask := func(points int) historySeries {
		status, raw := historyQuery(t, org, map[string]interface{}{
			"tag_ids": []int{fx.tagID},
			"start":   start.Add(-time.Second).UTC().Format(time.RFC3339),
			"end":     start.Add(10 * time.Minute).UTC().Format(time.RFC3339),
			"points":  points,
		})
		if status != http.StatusOK {
			t.Fatalf("points=%d: %d %s", points, status, truncate(raw))
		}
		var out historySeries
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return out
	}

	// Wait for the historian to have all of them.
	deadline := time.Now().Add(30 * time.Second)
	for len(ask(1000).values()) < readings {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d readings reached tag_history", len(ask(1000).values()), readings)
		}
		time.Sleep(time.Second)
	}

	// Room for every reading: the readings, no envelope.
	if all := ask(1000).Series[0]; all.Mode != "raw" || all.Columns["max"] != nil {
		t.Errorf("a window with fewer readings than points came back in intervals")
	}

	// Room for 10: intervals, fewer than the readings, the spike in a max.
	b := ask(10).Series[0]
	if n := len(b.Times); b.Mode != "interval" || n >= readings || n < 5 {
		t.Fatalf("mode %s, %d values for 10 points over %d readings", b.Mode, n, readings)
	}
	spike := false
	for _, v := range b.Columns["max"] {
		spike = spike || v != nil && *v == 99
	}
	if !spike {
		t.Errorf("the spike is in no interval's max: it was averaged away")
	}
}

// Named trend views belong to an organization: saved and listed there, not
// visible from another, and only trend views are stored.
func TestTrendViewsAreKeptPerOrganization(t *testing.T) {
	admin, _ := adminSession(t)
	mine := newFixture(t, admin)
	theirs := newFixture(t, admin)
	a := createOrgAdmin(t, admin, mine.org.ID, "tv-"+uniqueSuffix(), "trend-views-pass-1234")
	a.orgID = fmt.Sprintf("%d", mine.org.ID)
	b := createOrgAdmin(t, admin, theirs.org.ID, "tv-"+uniqueSuffix(), "trend-views-pass-1234")
	b.orgID = fmt.Sprintf("%d", theirs.org.ID)

	query := fmt.Sprintf("pens=%d%%3A3b82f6&range=24h", mine.tagID)
	if status, raw := a.do(http.MethodPost, "/api/trend-views", map[string]string{"name": "Pressioni", "query": query}); status != http.StatusCreated {
		t.Fatalf("save: %d %s", status, truncate(raw))
	}
	if status, raw := a.do(http.MethodPost, "/api/trend-views", map[string]string{"name": "x", "query": "pens=1&evil=1"}); status != http.StatusBadRequest {
		t.Errorf("a query that is not a trend view was answered %d %s", status, truncate(raw))
	}
	list := func(c *apiClient) []map[string]interface{} {
		status, raw := c.do(http.MethodGet, "/api/trend-views", nil)
		if status != http.StatusOK {
			t.Fatalf("list: %d %s", status, truncate(raw))
		}
		var out []map[string]interface{}
		_ = json.Unmarshal(raw, &out)
		return out
	}
	if l := list(a); len(l) != 1 || l[0]["name"] != "Pressioni" || l[0]["query"] != query {
		t.Errorf("own organization lists %v", l)
	}
	if l := list(b); len(l) != 0 {
		t.Errorf("another organization sees %v", l)
	}
}
