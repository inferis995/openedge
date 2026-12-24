package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/resources"
)

// Each round commands what the bookings call for, tries again what failed,
// and leaves alone the organizations that switched the module off.
func TestResourcesAreCommandedForTheirBookings(t *testing.T) {
	ctx := context.Background()
	b := &bookedResources{db: buildingstest.Open(t), kick: make(chan struct{}, 1)}
	b.store = &resources.Store{DB: b.db}
	for _, r := range []struct{ org, tag int }{{1, 1}, {1, 2}, {2, 21}} {
		code := fmt.Sprintf("R%d", r.tag)
		if _, err := b.store.SaveResource(ctx, r.org, 0, &resources.Resource{Code: code, CommandTagID: &r.tag, OnValue: 1, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.db.ExecContext(ctx, `CREATE TABLE audit_logs (id BIGSERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT,
		ip_address TEXT, user_agent TEXT, details JSONB, success BOOLEAN, org_id INT, created_at TIMESTAMPTZ DEFAULT NOW())`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, org := range []int{1, 2} {
		if _, err := b.store.SaveBooking(ctx, org, resources.Record{resources.FExternalID: "B", resources.FResource: map[int]string{1: "R1", 2: "R21"}[org],
			resources.FStart: now.Add(20 * time.Minute).Format(time.RFC3339)}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.db.ExecContext(ctx, `INSERT INTO organization_modules VALUES (2, 'resources', false)`); err != nil {
		t.Fatal(err)
	}
	log := func(org int) string {
		acts, err := b.store.ListActions(ctx, org, 0, now.Add(-time.Hour), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(acts))
		for i := range acts {
			a := &acts[i]
			out = append(out, fmt.Sprintf("%s %s %s %v %d %s", a.Resource, a.Action, a.Reason, a.BookingID != nil, a.Attempts, a.Detail))
		}
		return strings.Join(out, "; ")
	}
	b.run(ctx)
	b.run(ctx)
	// The first is booked within its half hour of lead; the second, never
	// commanded yet, is put off. There is no broker here.
	if got, want := log(1), "R1 on booking true 2 no broker; R2 off booking false 2 no broker"; got != want {
		t.Errorf("commands: %s\nwant %s", got, want)
	}
	if got := log(2); got != "" {
		t.Errorf("commands of an organization with the module off: %s", got)
	}
	// A failure that repeats at every round is in the audit log once. The log
	// is written in the background: wait for the two, then for one too many.
	audited := func() (n int) {
		if err := b.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'tag.write' AND NOT success
			AND details->>'error' = 'no broker'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for end := time.Now().Add(5 * time.Second); audited() < 2 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := audited(); n != 2 {
		t.Errorf("%d failures in the audit log, want 2", n)
	}
}
