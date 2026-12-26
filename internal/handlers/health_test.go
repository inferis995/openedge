package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// The statistics are read from what the database knows of itself, and a
// reading of the year 58948 neither is the newest nor breaks the answer.
func TestDBStats(t *testing.T) {
	d := historytest.New(t)
	t0 := time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)
	d.Exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz + make_interval(mins => i), 1, i FROM generate_series(0, 4999) i`, t0)
	d.Exec(`INSERT INTO tag_history (time, tag_id, value) VALUES ('58948-01-01', 1, 1)`)
	d.Exec(`ANALYZE tag_history`)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
	NewHealthHandler(d.DB, nil).DBStats(c)
	var s dbStats
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %v: %s", w.Code, err, w.Body)
	}
	if s.OldestTS == nil || !s.OldestTS.Equal(t0) || s.NewestTS == nil || !s.NewestTS.Equal(t0.Add(4999*time.Minute)) {
		t.Errorf("from %v to %v", s.OldestTS, s.NewestTS)
	}
	if s.HistorianRows < 4500 || s.HistorianRows > 5500 || s.HistorianSizeMB < 0.3 || s.DBSizeMB <= 0 || len(s.Tables) == 0 {
		t.Errorf("%+v", s)
	}
	for i := range s.Tables {
		if i > 0 && s.Tables[i].SizeMB > s.Tables[i-1].SizeMB {
			t.Errorf("not the largest first: %+v", s.Tables)
		}
	}
}
