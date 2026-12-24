package db

import (
	"context"
	"database/sql"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// silence stands between the pool and PostgreSQL, and can stop passing on what
// is said: the connections stay open and new ones are taken, as when the
// server's container is frozen.
type silence struct {
	net.Listener
	all atomic.Bool // everybody
	new atomic.Bool // who has connected since, unless it is to cancel
}

func behindSilence(t *testing.T) (*silence, *sql.DB) {
	t.Helper()
	dsn, err := url.Parse(os.Getenv("OPENEDGE_TEST_DSN"))
	if err != nil || dsn.Host == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	s := &silence{Listener: l}
	to := dsn.Host
	go func() {
		for {
			c, done := l.Accept()
			if done != nil {
				return
			}
			go s.pass(c, to)
		}
	}()
	dsn.Host = l.Addr().String()
	db, err := Open(dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return s, db
}

func (s *silence) pass(c net.Conn, to string) {
	defer func() { _ = c.Close() }()
	pg, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", to)
	if err != nil {
		return
	}
	defer func() { _ = pg.Close() }()
	mute := s.new.Load()
	speak := func(w io.Writer, r io.Reader) {
		b := make([]byte, 64<<10)
		for {
			n, err := r.Read(b)
			if err != nil {
				return
			}
			for s.all.Load() || mute && s.new.Load() && n != 16 { // 16: a request to cancel
				time.Sleep(10 * time.Millisecond)
			}
			if _, err := w.Write(b[:n]); err != nil {
				return
			}
		}
	}
	go func() {
		defer func() { _ = c.Close() }()
		speak(c, pg)
	}()
	speak(pg, c)
}

// within runs f and fails if it takes longer.
func within(t *testing.T, limit time.Duration, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	began := time.Now()
	go func() { done <- f() }()
	select {
	case err := <-done:
		t.Logf("%s: %v after %v", what, err, time.Since(began).Round(time.Millisecond))
		return err
	case <-time.After(limit):
		t.Fatalf("%s: still waiting after %v", what, limit)
		return nil
	}
}

func ask(db *sql.DB, limit time.Duration, query string) error {
	ctx := context.Background()
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	var s string
	return db.QueryRowContext(ctx, query).Scan(&s)
}

// PostgreSQL stops answering without closing anything. Who had a limit gets its
// error, and so does who had none; until it is back the others are told at once.
func TestNobodyWaitsForAPostgreSQLThatSaysNothing(t *testing.T) {
	t.Parallel()
	s, db := behindSilence(t)
	noLimit := make(chan error, 1)
	go func() { noLimit <- ask(db, 0, `SELECT pg_sleep(1)`) }()
	if err := ask(db, 0, `SELECT pg_sleep(0.2)`); err != nil { // and a session that stays
		t.Fatal(err)
	}
	s.all.Store(true)

	if err := within(t, connectTimeout+2*time.Second, "a statement with a limit", func() error {
		return ask(db, 500*time.Millisecond, `SELECT 1`)
	}); err == nil {
		t.Fatal("an answer out of the silence")
	}
	if err := within(t, time.Second, "a statement without one", func() error { return <-noLimit }); err == nil {
		t.Error("an answer out of the silence")
	}
	for range 5 {
		if err := within(t, 500*time.Millisecond, "the next", func() error { return ask(db, 0, `SELECT 1`) }); err == nil ||
			!strings.Contains(err.Error(), "does not answer") {
			t.Errorf("the reason is not given: %v", err)
		}
	}

	s.all.Store(false)
	for end := time.Now().Add(connectTimeout + 2*askAgain); ; time.Sleep(50 * time.Millisecond) {
		err := ask(db, time.Second, `SELECT 1`)
		if err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("PostgreSQL is back and is not asked: %v", err)
		}
	}
}

// A new session that has to wait says that the disk is slow, not that the
// server is gone: what is running goes on.
func TestASlowStartOfASessionDoesNotCutTheOthersOff(t *testing.T) {
	t.Parallel()
	s, db := behindSilence(t)
	long := make(chan error, 1)
	go func() { long <- ask(db, 0, `SELECT pg_sleep(8)`) }()
	time.Sleep(300 * time.Millisecond)
	s.new.Store(true)
	if err := within(t, 3*(connectTimeout+time.Second), "a new session", func() error { return ask(db, 0, `SELECT 1`) }); err == nil {
		t.Fatal("an answer out of the silence")
	}
	if err := within(t, 10*time.Second, "the statement that was running", func() error { return <-long }); err != nil {
		t.Errorf("cut off: %v", err)
	}
	if err := ask(db, 0, `SELECT 1`); err != nil {
		t.Errorf("the session that was there is not used: %v", err)
	}
}

// Who has little time finds out nothing about the server.
func TestAShortLimitCutsNobodyOff(t *testing.T) {
	t.Parallel()
	_, db := behindSilence(t)
	long := make(chan error, 1)
	go func() { long <- ask(db, 0, `SELECT pg_sleep(1)`) }()
	time.Sleep(200 * time.Millisecond)
	for range 20 {
		if err := ask(db, time.Microsecond, `SELECT 1`); err == nil {
			t.Fatal("no limit")
		}
	}
	if err := <-long; err != nil {
		t.Errorf("cut off: %v", err)
	}
	if err := ask(db, 0, `SELECT 1`); err != nil {
		t.Error(err)
	}
}
