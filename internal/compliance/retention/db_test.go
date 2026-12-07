package retention_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/retention"
)

// A history policy archives, then deletes, what is older than it allows,
// except what a legal hold covers; the archive holds exactly the rows
// deleted and verifies on its own.
func TestHistoryRetentionWithLegalHold(t *testing.T) { //nolint:gocyclo // one scenario, checked step by step
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	st := &retention.Store{DB: db, Now: func() time.Time { return now }}
	// Tags 1 and 2 (org 1) and 4 (org 2): one row a day for 60 days.
	compliancetest.Exec(t, db, `INSERT INTO tag_history (time, tag_id, value)
		SELECT '2026-12-07 06:00+00'::timestamptz - make_interval(days => d), t, d FROM generate_series(0, 59) d, (VALUES (1), (2), (4)) v(t)`)
	from, to := now.AddDate(0, 0, -50), now.AddDate(0, 0, -40)
	hold := &retention.Hold{Name: "Ispezione", DataClass: retention.ClassHistory, TagIDs: []int{1}, From: &from, To: &to}
	if err := st.CreateHold(ctx, 1, hold, "qa"); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateHold(ctx, 1, &retention.Hold{Name: "x", DataClass: retention.ClassHistory, TagIDs: []int{4}}, "qa"); err == nil {
		t.Fatal("a hold on another organization's tag")
	}
	grp := &retention.TagGroup{Name: "Celle", TagIDs: []int{1, 2}}
	if err := st.SaveGroup(ctx, 1, grp); err != nil {
		t.Fatal(err)
	}
	p := &retention.Policy{Name: "Storico 30 giorni", DataClass: retention.ClassHistory, TagGroupID: &grp.ID, RetainDays: 30, Enabled: true, OrgID: 1}
	if err := st.SavePolicy(ctx, 1, p, "qa"); err != nil {
		t.Fatal(err)
	}
	res, err := st.Run(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	// Days 30..59 old go: 30 rows per tag, minus the 10 held days of tag 1.
	if res.Deleted != 50 || res.Archived != 50 || res.ArchiveID == 0 || len(res.Held) != 1 {
		t.Fatalf("run: %+v", res)
	}
	count := func(q string) int {
		var n int
		if err = db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM tag_history WHERE tag_id = 1`); n != 40 {
		t.Fatalf("tag 1 keeps 30 recent + 10 held rows, has %d", n)
	}
	if n := count(`SELECT count(*) FROM tag_history WHERE tag_id = 4`); n != 60 {
		t.Fatalf("the other organization's tag was touched: %d", n)
	}
	data, a, err := st.ArchiveContent(ctx, 1, res.ArchiveID)
	if err != nil {
		t.Fatal(err)
	}
	chk, err := retention.VerifyArchive(data)
	if err != nil || !chk.OK || chk.Rows != 50 || chk.Manifest.PolicyName != "Storico 30 giorni" || len(chk.Manifest.HoldsRespected) != 1 {
		t.Fatalf("archive %+v %v", chk, err)
	}
	if !strings.HasPrefix(a.DataClass, "history") {
		t.Fatal(a.DataClass)
	}
	if _, _, aerr := st.ArchiveContent(ctx, 2, res.ArchiveID); aerr == nil {
		t.Fatal("another organization read our archive")
	}
	// Released, the hold no longer keeps anything.
	if err = st.ReleaseHold(ctx, 1, hold.ID, "qa"); err != nil {
		t.Fatal(err)
	}
	if res, err = st.Run(ctx, p); err != nil || res.Deleted != 10 {
		t.Fatalf("after the release: %+v %v", res, err)
	}
}

// The audit trail's policy archives its oldest records and purges them;
// the chain still verifies.
func TestAuditRetention(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		compliancetest.Exec(t, db, `INSERT INTO audit_logs (user_id, username, action, created_at) VALUES (1, 'alice', 'login', now() - interval '400 days')`)
	}
	for i := 0; i < 3; i++ {
		compliancetest.Exec(t, db, `INSERT INTO audit_logs (user_id, username, action) VALUES (1, 'alice', 'login')`)
	}
	st := &retention.Store{DB: db}
	p := &retention.Policy{Name: "Audit 1 anno", DataClass: retention.ClassAudit, RetainDays: 365, Enabled: true, OrgID: 1}
	if err := st.SavePolicy(ctx, 1, p, "qa"); err != nil {
		t.Fatal(err)
	}
	res, err := st.Run(ctx, p)
	if err != nil || res.Deleted != 5 || res.Archived != 5 {
		t.Fatalf("%+v %v", res, err)
	}
	v, err := chain.VerifyOrg(ctx, db, 1, "test")
	if err != nil || !v.OK || v.PurgedThroughSeq != 5 {
		t.Fatalf("chain after the purge: %+v %v", v, err)
	}
	recs, _ := chain.List(ctx, db, 1, &chain.Filter{Action: "audit.purge"})
	if len(recs) != 1 {
		t.Fatalf("the purge leaves its own record: %+v", recs)
	}
}

// A day's proof, then a value changed in the history: the verification
// names the tag.
func TestProofDetectsChange(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	compliancetest.Exec(t, db, `INSERT INTO tag_history (time, tag_id, value)
		SELECT '2026-12-01 00:00+00'::timestamptz + make_interval(mins => m), t, m * 0.1 FROM generate_series(0, 1439, 10) m, (VALUES (1), (2)) v(t)`)
	st := &retention.Store{DB: db}
	groups, err := st.ProofGroups(ctx, 1)
	if err != nil || len(groups) != 1 || groups[0].Key != "all" || len(groups[0].Tags) != 3 {
		t.Fatalf("groups %+v %v", groups, err)
	}
	p, made, err := st.ComputeProof(ctx, 1, &groups[0], time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || !made || p.Rows != 288 || p.Tags != 2 {
		t.Fatalf("proof %+v %v", p, err)
	}
	if _, made, _ := st.ComputeProof(ctx, 1, &groups[0], time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); made {
		t.Fatal("a day is proven once")
	}
	chk, err := st.VerifyProof(ctx, 1, p.ID)
	if err != nil || !chk.OK {
		t.Fatalf("unchanged: %+v %v", chk, err)
	}
	compliancetest.Exec(t, db, `UPDATE tag_history SET value = 99 WHERE tag_id = 2 AND time = '2026-12-01 12:00+00'`)
	chk, _ = st.VerifyProof(ctx, 1, p.ID)
	if chk.OK || len(chk.ChangedTags) != 1 || chk.ChangedTags[0] != 2 {
		t.Fatalf("changed: %+v", chk)
	}
	compliancetest.Exec(t, db, `INSERT INTO tag_history (time, tag_id, value) VALUES ('2026-12-01 13:00+00', 3, 1)`)
	chk, _ = st.VerifyProof(ctx, 1, p.ID)
	if len(chk.ChangedTags) != 2 || chk.ChangedTags[1] != 3 {
		t.Fatalf("a tag with rows that were not there: %+v", chk)
	}
	if _, err := st.VerifyProof(ctx, 2, p.ID); err == nil {
		t.Fatal("another organization verified our proof")
	}
}
