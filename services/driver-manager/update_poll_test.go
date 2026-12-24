package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// An update that cannot be used is not taken again while the platform does
// not know that it failed: it would be applied, and the drivers restarted, at
// every poll.
func TestAFailedUpdateIsNotTakenAgainUntilReported(t *testing.T) {
	var downloads, reports atomic.Int32
	var refuse atomic.Bool
	refuse.Store(true)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/api/edge/update-check", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"update_available": true, "approved": true, "release_id": 7,
			"version": "2.0", "artifact_url": srv.URL + "/artifact", "sha256": "0000"})
	})
	mux.HandleFunc("/artifact", func(w http.ResponseWriter, _ *http.Request) { downloads.Add(1); _, _ = w.Write([]byte("not it")) })
	mux.HandleFunc("/api/edge/update-status", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Status string `json:"status"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Status != "failed" {
			t.Errorf("reported %q", body.Status)
		}
		if refuse.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		reports.Add(1)
	})
	for i := 0; i < 3; i++ {
		checkAndApplyUpdate(1, "1.0", srv.URL, "k")
	}
	if downloads.Load() != 1 {
		t.Errorf("taken %d times while the failure could not be reported", downloads.Load())
	}
	refuse.Store(false)
	checkAndApplyUpdate(1, "1.0", srv.URL, "k") // reports it; the platform decides what is next
	if reports.Load() == 0 {
		t.Error("the failure was never reported")
	}
}
