package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// broker keeps what is published, by topic.
type broker struct {
	kept   map[string]models.TagPayload
	refuse string
}

func (b *broker) Publish(string, interface{}) error { return nil }

func (b *broker) PublishWithQoS(topic string, payload interface{}, _ byte, retained bool) error {
	if b.refuse != "" && strings.Contains(topic, b.refuse) {
		return errors.New("refused")
	}
	var p models.TagPayload
	if err := json.Unmarshal([]byte(payload.(string)), &p); err != nil {
		return err
	}
	if !retained {
		return errors.New("not retained")
	}
	b.kept[topic] = p
	return nil
}

func TestLastReadings(t *testing.T) {
	d := historytest.New(t)
	now := time.Now().Truncate(time.Second)
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	d.Put(1, at(3*time.Hour), 40)
	d.Put(1, at(2*time.Hour), 42)
	d.Bad(1, at(time.Hour))
	d.Put(2, at(time.Hour), 7)
	d.Exec(`UPDATE tag_history SET quality = 1 WHERE tag_id = 2`)
	d.Bad(3, at(time.Hour))
	d.Put(4, at(time.Hour), 9)
	d.Put(4, now.Add(24*time.Hour), 10) // a clock that is wrong
	d.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'pane')`, at(2*time.Hour))
	d.Bad(5, at(time.Minute))

	got, err := lastReadings(context.Background(), d.DB, []int64{1, 2, 3, 4, 5, 6})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]lastReading{
		1: {42.0, 2, at(time.Hour)},
		2: {7.0, 1, at(time.Hour)},
		3: {nil, 2, at(time.Hour)},
		4: {9.0, 0, at(time.Hour)},
		5: {"pane", 2, at(time.Minute)},
	}
	if len(got) != len(want) {
		t.Errorf("%d tags, want %d: %v", len(got), len(want), got)
	}
	for id, w := range want {
		if g := got[id]; g.Value != w.Value || g.Quality != w.Quality || !g.At.Equal(w.At) {
			t.Errorf("tag %d: %+v, want %+v", id, g, w)
		}
	}
}

// What is published again has the time and the quality of the reading: a tag
// whose gateway is away is not good.
func TestRepublishRetained(t *testing.T) {
	d := historytest.New(t)
	d.Exec(`CREATE TABLE uns_topic_pins (tag_id INT, topic TEXT)`)
	d.Exec(`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`)
	d.Exec(`CREATE TABLE assets (id INT, org_id INT, area_id INT, name TEXT, line TEXT, equipment_type TEXT, description TEXT)`)
	now := time.Now().Truncate(time.Second)
	d.Put(1, now.Add(-2*time.Hour), 42)
	d.Bad(1, now.Add(-time.Hour))
	d.Put(2, now.Add(-3*time.Hour), 7.5)
	d.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'pane')`, now.Add(-time.Minute))
	d.Put(6, now, 1)

	b := &broker{kept: map[string]models.TagPayload{}}
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(`{"org_id": 1}`))
	NewSystemHandler(d.DB, b, nil).RepublishRetained(c)
	var res republished
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if res.Published != 3 || res.Skipped != 2 || res.Failed != 0 {
		t.Errorf("%+v, want 3 published and the 2 without a reading skipped", res)
	}
	got := map[int]models.TagPayload{}
	for _, p := range b.kept {
		got[p.TagID] = p
	}
	for id, want := range map[int]models.TagPayload{
		1: {TagID: 1, OrgID: 1, Value: 42.0, Quality: 2, Timestamp: now.Add(-time.Hour).UnixMilli(), EUScaled: true},
		2: {TagID: 2, OrgID: 1, Value: 7.5, Quality: 0, Timestamp: now.Add(-3 * time.Hour).UnixMilli(), EUScaled: true},
		5: {TagID: 5, OrgID: 1, Value: "pane", Quality: 0, Timestamp: now.Add(-time.Minute).UnixMilli(), EUScaled: true},
	} {
		if got[id] != want {
			t.Errorf("tag %d: %+v, want %+v", id, got[id], want)
		}
	}
	if len(got) != 3 {
		t.Errorf("published for %d tags: %+v", len(got), got)
	}
}
