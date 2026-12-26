package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/ralph/industrial-edge-middleware/internal/batch"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/resources"
	"github.com/ralph/industrial-edge-middleware/internal/sequences"
)

// Starting while the database is being upgraded, and running when an upgrade
// did not go through.
//
// The upgrade runs before anything else and can take minutes on a large
// database. The port is open all the same: /health answers 200 (the process is
// alive: nobody should restart it now), /ready answers 503 with what is going
// on, and so does the rest.
//
// When a statement that the release needs has failed, core-api starts anyway,
// without accepting changes. Refusing to start would take the plant's screens
// and alarms away for a problem that may be in a corner of the schema; working
// as if nothing had happened, as it used to do, accepted changes that the
// audit trail could not record. So: live values, alarms, history and every
// page to read; signing in and acknowledging alarms; stopping what the plant's
// own logic, which goes on, is doing; and nothing else that configures or
// commands, until the upgrade, which is tried again by itself, is complete.
// OPENEDGE_ALLOW_INCOMPLETE_SCHEMA=true lifts the block.

// frontDoor is the HTTP server from the first moment of the process.
type frontDoor struct {
	srv    *http.Server
	router atomic.Pointer[gin.Engine]
}

func openFrontDoor(port string) *frontDoor {
	f := &frontDoor{}
	f.srv = newHTTPServer(":"+port, f)
	// Listening before going on: a port already taken stops the process now,
	// not after an upgrade of the database.
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", f.srv.Addr)
	if err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
	go func() {
		log.Printf("Starting server on port %s", port)
		if err := f.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()
	return f
}

// open hands the requests over to the complete router.
func (f *frontDoor) open(router *gin.Engine) *http.Server {
	f.router.Store(router)
	return f.srv
}

func (f *frontDoor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if router := f.router.Load(); router != nil {
		router.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.URL.Path == "/health" {
		_, _ = fmt.Fprintf(w, `{"status":"ok","starting":true,"ts":%d}`, time.Now().Unix())
		return
	}
	reason := "OpenEdge is starting"
	if st := db.Schema(); st.State == db.SchemaMigrating {
		reason = st.Reason
		if st.StartedAt != nil {
			reason += ", since " + time.Since(*st.StartedAt).Round(time.Second).String()
		}
	}
	w.Header().Set("Retry-After", "5")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = fmt.Fprintf(w, `{"status":"not_ready","error":%q,"code":"starting"}`, "schema: "+reason)
}

// refuseNewerSchema stops the process on a database that a newer major release
// has already migrated: this binary would not fail on it, it would write what
// the newer one no longer understands.
func refuseNewerSchema() {
	st := db.Schema()
	if st.State != db.SchemaNewer {
		return
	}
	log.Printf("OpenEdge does not start: %s.", st.Reason)
	log.Printf("Start the newer version again, or restore the backup taken before the upgrade and start this one. " +
		"To start anyway, at your own risk, set " + db.EnvAllowNewerSchema + "=true in .env.")
	os.Exit(1)
}

// schemaGate refuses the changes while the schema is incomplete.
func schemaGate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if ok, reason := db.SchemaUsable(); !ok && !allowedIncomplete(c.Request.Method, c.Request.URL.Path) && !stopsThePlant(c.Request) {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": "Changes are not accepted: " + reason + ". It is tried again automatically; " +
					"the platform administrator sees the details in System > Diagnostics.",
				"code": "schema_incomplete",
			})
			return
		}
		c.Next()
	}
}

// allowedIncomplete reports whether a request goes through on an incomplete
// schema: reading (also the questions long enough to be a POST), signing in and
// out, acknowledging alarms, the boxes' heartbeats, and the backups that are
// the way out.
func allowedIncomplete(method, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	for _, p := range []string{"/api/auth/", "/oauth/", "/api/edge/", "/api/system/backup", "/api/system/restore",
		"/api/history/", "/api/i3x/v1/properties/values"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	alarm := strings.HasPrefix(path, "/api/alarms/") || strings.HasPrefix(path, "/api/i3x/v1/alarms/")
	return alarm && (strings.HasSuffix(path, "/ack") || strings.HasSuffix(path, "/acknowledge")) ||
		strings.HasPrefix(path, "/api/") && strings.HasSuffix(path, "/preview")
}

// stopRequests are the requests that stop, hold, abort or release something in
// the plant. Where the same address also starts and resumes, field is the one of
// the body that tells, and values what goes through.
var stopRequests = []struct {
	method, path string
	field        string
	values       []string
}{
	{method: http.MethodPost, path: "/api/sequences/*/abort"},
	{http.MethodPost, "/api/sequence-runs/*/commands", "command", []string{sequences.CmdHold, sequences.CmdAbort}},
	{http.MethodPost, "/api/batches/*/commands", "command", []string{batch.CmdHold, batch.CmdPause, batch.CmdStop, batch.CmdAbort}},
	// Gives a point back to the BMS.
	{method: http.MethodPost, path: "/api/tags/*/release"},
	// The protection is in force again.
	{method: http.MethodDelete, path: "/api/interlocks/*/bypass"},
	// The end of what somebody forced by hand.
	{method: http.MethodDelete, path: "/api/automation/schedules/*/override"},
	{method: http.MethodPost, path: "/api/automation/scenes/*/deactivate"},
	{http.MethodPut, "/api/resources/*/mode", "mode", []string{resources.ModeOff, resources.ModeAuto}},
}

// stopsThePlant reports whether a request is one of stopRequests. A record of it
// that may be missing is a smaller harm than a sequence nobody can stop.
func stopsThePlant(r *http.Request) bool {
	for _, s := range stopRequests {
		if ok, _ := path.Match(s.path, r.URL.Path); ok && r.Method == s.method {
			return s.field == "" || slices.Contains(s.values, peekField(r, s.field))
		}
	}
	return false
}

// peekField is a text field of the JSON body, which stays whole for the handler.
func peekField(r *http.Request, field string) string {
	if r.Body == nil {
		return ""
	}
	head, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), r.Body), r.Body}
	if err != nil {
		return ""
	}
	// Read as the handlers do, or the two could understand different commands.
	var body struct {
		Command string `json:"command"`
		Mode    string `json:"mode"`
	}
	if json.NewDecoder(bytes.NewReader(head)).Decode(&body) != nil {
		return ""
	}
	if field == "mode" {
		return body.Mode
	}
	return body.Command
}

// refuseIncomplete refuses the writes that somebody outside asks for over MQTT
// while the schema is incomplete, as schemaGate does for the API's. The plant's
// own logic (rules, sequences, interlocks, schedules) goes on: stopping it half
// way would be worse than a record that is missing.
func refuseIncomplete(via string) error {
	switch via {
	case "mqtt", "cloud", "uns", sparkplugSource:
		if ok, reason := db.SchemaUsable(); !ok {
			return errors.New("commands are not accepted: " + reason)
		}
	}
	return nil
}

// The schema's state for the monitoring: unlike /ready, these survive in the
// graphs after the problem is gone.
var (
	_ = promauto.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "openedge_schema_ready",
		Help: "1 when the database schema is the one this release needs, 0 while it is being upgraded or when the upgrade is incomplete.",
	}, func() float64 {
		if st := db.Schema(); st.State == db.SchemaIncomplete || !st.Ready() {
			return 0
		}
		return 1
	})
	_ = promauto.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "openedge_schema_failed_statements",
		Help: "Statements of the last schema upgrade that failed and that the release needs.",
	}, func() float64 { return float64(len(db.Schema().Failed)) })
	_ = promauto.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "openedge_schema_background_jobs",
		Help: "Parts of the last upgrade still to be finished in the background (indexes, sealing of the audit trail).",
	}, func() float64 {
		n := 0
		for _, j := range db.Schema().Background {
			if j.State != "done" {
				n++
			}
		}
		return float64(n)
	})
)
