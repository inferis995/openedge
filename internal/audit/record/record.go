// Package record writes the rows of the audit trail (audit_logs).
//
// Writing one must not hold up, nor undo, the action it is about, so it is
// done beside it; but a record that could not be written must not pass
// unnoticed either. A failed write is repeated for about a minute, which
// covers a restart of the database; if it still fails, the whole record goes
// to the log, a counter goes up and a critical security event is raised.
//
// Apart from package audit, which knows about requests and users, because the
// sign-in (internal/auth) writes records too and audit depends on it.
package record

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Record is one row. Organization 0 lets the database work it out (the
// details' org_id, the user's organization).
type Record struct {
	UserID    int             `json:"user_id,omitempty"`
	Username  string          `json:"username"`
	Action    string          `json:"action"`
	IP        string          `json:"ip_address"`
	UserAgent string          `json:"user_agent"`
	Details   json.RawMessage `json:"details,omitempty"`
	Success   bool            `json:"success"`
	Org       int             `json:"org_id,omitempty"`
	At        time.Time       `json:"at"`
}

var failures = promauto.NewCounter(prometheus.CounterOpts{
	Name: "openedge_audit_write_failures_total",
	Help: "Audit records that could not be written to the database (each one is in the log, marked AUDIT RECORD NOT STORED).",
})

// Between the attempts. A few records wait like this; with maxWaiting of them
// the database is not coming back soon, and the next ones go to the log at once.
var retryAfter = []time.Duration{time.Second, 4 * time.Second, 15 * time.Second, 40 * time.Second}

const maxWaiting = 500

var (
	waiting  atomic.Int64
	pending  sync.WaitGroup
	stopping = make(chan struct{})
	stopOnce sync.Once
	// lastEvent is when the last security event was raised: one an hour says
	// as much as one per record.
	lastEvent atomic.Int64
)

// Write stores r, now or in the next minute. It returns at once.
//
//nolint:gocritic // a copy on purpose: it outlives the caller's
func Write(db *sql.DB, r Record) {
	if db == nil {
		return
	}
	if r.At.IsZero() {
		r.At = time.Now()
	}
	r.clean()
	pending.Add(1)
	go func() {
		defer pending.Done()
		store(db, &r)
	}()
}

// Flush is for the shutdown: it gives the records still being written until
// timeout, without waiting between attempts.
func Flush(timeout time.Duration) {
	stopOnce.Do(func() { close(stopping) })
	done := make(chan struct{})
	go func() { pending.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func store(db *sql.DB, r *Record) {
	err := insert(db, r)
	if err == nil {
		return
	}
	if waiting.Add(1) <= maxWaiting {
		for _, d := range retryAfter {
			if !worthRetrying(err) {
				break
			}
			select {
			case <-time.After(d):
			case <-stopping:
			}
			if err = insert(db, r); err == nil {
				waiting.Add(-1)
				return
			}
		}
	}
	waiting.Add(-1)
	failures.Inc()
	raw, _ := json.Marshal(r)
	log.Printf("[AUDIT] AUDIT RECORD NOT STORED: %v: %s", err, raw)
	raise(db, r, err)
}

func insert(db *sql.DB, r *Record) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var user, org, details interface{}
	if r.UserID > 0 {
		user = r.UserID
	}
	if r.Org > 0 {
		org = r.Org
	}
	if len(r.Details) > 0 {
		details = []byte(r.Details)
	}
	// By its age, in the database's clock and time zone, as the column's own
	// default: a record stored late keeps the time of the action.
	const columns, values = `user_id, username, action, ip_address, user_agent, details, success, created_at`,
		`$1, $2, $3, $4, $5, $6, $7, (NOW() - make_interval(secs => $8))::timestamp`
	args := []interface{}{user, r.Username, r.Action, r.IP, r.UserAgent, details, r.Success, time.Since(r.At).Seconds()}
	if org == nil {
		_, err := db.ExecContext(ctx, `INSERT INTO audit_logs (`+columns+`) VALUES (`+values+`)`, args...)
		return err
	}
	args = append(args, org)
	_, err := db.ExecContext(ctx, `INSERT INTO audit_logs (`+columns+`, org_id) VALUES (`+values+`, $9)`, args...)
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "42703" {
		// The upgrade that adds the column has not succeeded yet: the
		// organization goes in the details rather than the record nowhere.
		// #nosec G202 -- both lists are constants of this package.
		_, err = db.ExecContext(ctx, `INSERT INTO audit_logs (`+columns+`) VALUES (`+
			strings.Replace(values, "$6", "jsonb_build_object('org_id', $9::int) || COALESCE($6::jsonb, '{}'::jsonb)", 1)+`)`, args...)
	}
	return err
}

// worthRetrying: not when the database has understood the record and refused
// it, which it would do again.
func worthRetrying(err error) bool {
	var pe *pq.Error
	if !errors.As(err, &pe) {
		return true
	}
	switch pe.Code.Class() {
	case "22", "23", "42", "P0": // data, constraint, missing column or privilege, raised by a trigger
		return false
	}
	return true
}

// raise tells the people who watch security events (the Security page, the
// SIEM export), if at least that can be written.
func raise(db *sql.DB, r *Record, cause error) {
	last := lastEvent.Load()
	if time.Now().Unix()-last < 3600 || !lastEvent.CompareAndSwap(last, time.Now().Unix()) {
		return
	}
	detail, _ := json.Marshal(map[string]interface{}{"action": r.Action, "username": r.Username, "error": cause.Error(),
		"note": "the server log has every record that was not stored"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, `INSERT INTO security_events (event_type, severity, actor, resource, detail)
		VALUES ('audit_write_failed', 'critical', 'system', 'audit_logs', $1)`, detail); err != nil {
		lastEvent.Store(0)
	}
}

// clean makes every field fit its column: what a client sends (its name, its
// user agent) must not decide whether there is a record.
func (r *Record) clean() {
	if r.IP == "" {
		r.IP = "0.0.0.0"
	}
	r.Username, r.Action = fit(r.Username, 255), fit(r.Action, 50)
	r.IP, r.UserAgent = fit(r.IP, 45), fit(r.UserAgent, 2000)
	r.Details = bytes.ReplaceAll(bytes.ToValidUTF8(r.Details, []byte("\ufffd")), []byte(`\u0000`), []byte(`\ufffd`))
}

func fit(s string, limit int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\ufffd")
	if rs := []rune(s); len(rs) > limit {
		s = string(rs[:limit])
	}
	return s
}
