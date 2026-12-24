package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/ralph/industrial-edge-middleware/internal/db"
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
// page to read; signing in and acknowledging alarms; and nothing that
// configures or commands, until the upgrade, which is tried again by itself,
// is complete. OPENEDGE_ALLOW_INCOMPLETE_SCHEMA=true lifts the block.

// frontDoor is the HTTP server from the first moment of the process.
type frontDoor struct {
	srv    *http.Server
	router atomic.Pointer[gin.Engine]
}

func openFrontDoor(port string) *frontDoor {
	f := &frontDoor{}
	f.srv = &http.Server{Addr: ":" + port, Handler: f, ReadHeaderTimeout: 30 * time.Second}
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
		if ok, reason := db.SchemaUsable(); !ok && !allowedIncomplete(c.Request.Method, c.Request.URL.Path) {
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
