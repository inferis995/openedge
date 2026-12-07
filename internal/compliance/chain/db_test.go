package chain_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
)

func insert(t *testing.T, db *sql.DB, n int, user int, action string) {
	t.Helper()
	for i := 0; i < n; i++ {
		compliancetest.Exec(t, db, `INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
			VALUES (`+itoa(user)+`, 'u', '`+action+`', '10.0.0.1', 'test', '{"tag_id": 7, "value": 1.5, "ü": "è"}', true)`)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "NULL"
	}
	return string(rune('0' + n))
}

// The database's canonical form (audit_canonical) and Go's (Canonical)
// are the same bytes for every stored record, and the stored hash is the
// one Go computes.
func TestCanonicalMatchesTheDatabase(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	insert(t, db, 3, 1, "tag.write")
	insert(t, db, 2, 0, "login")
	compliancetest.Exec(t, db, `INSERT INTO audit_logs (username, action, details, success) VALUES ('mqtt:org-2', 'tag.write', NULL, NULL)`)
	recs, err := chain.List(ctx, db, 1, &chain.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("org 1 has %d records, want 3 (the user's organization)", len(recs))
	}
	rows, err := db.QueryContext(ctx, `SELECT l.chain_seq, audit_canonical(l), l.hash, COALESCE(l.org_id, 0) FROM audit_logs l ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var seq int64
		var canon, hash string
		var org int
		if err := rows.Scan(&seq, &canon, &hash, &org); err != nil {
			t.Fatal(err)
		}
		res, err := chain.VerifyOrg(ctx, db, org, "test")
		if err != nil || !res.OK {
			t.Fatalf("org %d: %+v %v", org, res, err)
		}
		n++
	}
	if n != 6 {
		t.Fatalf("%d rows", n)
	}
	// Byte for byte, through the walker's own reading.
	var canon string
	if err := db.QueryRowContext(ctx, `SELECT audit_canonical(l) FROM audit_logs l WHERE COALESCE(org_id, 0) = 2`).Scan(&canon); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(canon, "username=10:mqtt:org-2\n") || !strings.Contains(canon, "success=-\n") || !strings.Contains(canon, "details=-\n") {
		t.Fatalf("canonical form of a record with NULLs:\n%s", canon)
	}
}

// UPDATE, DELETE and TRUNCATE on the trail are refused by the database,
// and so is deleting a user (it would rewrite the records' user_id).
func TestAuditTableIsAppendOnly(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	insert(t, db, 2, 1, "tag.write")
	compliancetest.Exec(t, db, `INSERT INTO esign_signatures (org_id, user_id, username, printed_name, action, record_type, record_id,
		record_hash, meaning) VALUES (1, 1, 'alice', 'Alice', 'recipe.load', 'recipe', '1', 'h', 'performed')`)
	for _, q := range []string{
		`UPDATE audit_logs SET action = 'nothing' WHERE id = 1`,
		`UPDATE audit_logs SET details = '{}'`,
		`DELETE FROM audit_logs WHERE id = 2`,
		`TRUNCATE audit_logs`,
		`UPDATE esign_signatures SET meaning = 'x'`,
	} {
		_, err := db.ExecContext(ctx, q)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: %v, want append-only refusal", q, err)
		}
	}
	// The purge switch alone deletes nothing: the head must say what was archived.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tx.ExecContext(ctx, `SELECT set_config('openedge.audit_purge', 'on', true)`)
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_logs WHERE id = 1`); err == nil {
		t.Error("delete with only the purge switch")
	}
	_ = tx.Rollback()
	// A user's deletion leaves their records as they are.
	compliancetest.Exec(t, db, `DELETE FROM users WHERE id = 1`)
	var uid sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT user_id FROM audit_logs WHERE id = 1`).Scan(&uid); err != nil || uid.Int64 != 1 {
		t.Fatalf("user_id after the user's deletion: %v %v", uid, err)
	}
	if res, err := chain.VerifyOrg(ctx, db, 1, "test"); err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
}

// A record changed directly in the database, by someone able to switch the
// protection off, is found by the verification at its sequence number.
func TestTamperIsDetected(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	insert(t, db, 10, 1, "tag.write")
	var id, seq int64
	if err := db.QueryRowContext(ctx, `SELECT id, chain_seq FROM audit_logs WHERE org_id = 1 AND chain_seq = 6`).Scan(&id, &seq); err != nil {
		t.Fatal(err)
	}
	compliancetest.Exec(t, db,
		`ALTER TABLE audit_logs DISABLE TRIGGER audit_logs_immutable`,
		`UPDATE audit_logs SET details = '{"tag_id": 7, "value": 99}' WHERE chain_seq = 6 AND org_id = 1`,
		`ALTER TABLE audit_logs ENABLE TRIGGER audit_logs_immutable`)
	res, err := chain.VerifyOrg(ctx, db, 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Broken == nil || res.Broken.Seq != 6 || res.Broken.ID != id || res.Broken.Kind != chain.BrokenHash {
		t.Fatalf("tamper: %+v", res.Broken)
	}
	last, err := chain.LastVerified(ctx, db, 1)
	if err != nil || last == nil || last.OK || last.FirstBrokenSeq == nil || *last.FirstBrokenSeq != 6 {
		t.Fatalf("recorded verification: %+v %v", last, err)
	}
	// A row deleted behind the trigger's back is a gap.
	compliancetest.Exec(t, db,
		`ALTER TABLE audit_logs DISABLE TRIGGER audit_logs_immutable`,
		`UPDATE audit_logs SET details = '{"tag_id": 7, "value": 1.5, "ü": "è"}' WHERE chain_seq = 6 AND org_id = 1`,
		`DELETE FROM audit_logs WHERE chain_seq = 3 AND org_id = 1`,
		`ALTER TABLE audit_logs ENABLE TRIGGER audit_logs_immutable`)
	res, _ = chain.VerifyOrg(ctx, db, 1, "test")
	if res.OK || res.Broken.Seq != 4 || res.Broken.Kind != chain.BrokenSequence {
		t.Fatalf("deletion: %+v", res.Broken)
	}
}

// Rows written before the chain existed are sealed after a genesis record
// marked pre-existing, in their order, and verify.
func TestPreExistingRowsAreChainedFromAGenesis(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{Before: []string{
		`INSERT INTO audit_logs (user_id, username, action, details) VALUES (1, 'alice', 'login', NULL), (2, 'bob', 'tag.write', '{"value": 3}')`,
		`INSERT INTO audit_logs (user_id, username, action, details) VALUES (3, 'eve', 'login', NULL)`,
		`INSERT INTO audit_logs (username, action, details) VALUES ('mqtt:org-2', 'tag.write', '{"org_id": 2}')`,
	}})
	ctx := context.Background()
	recs, err := chain.List(ctx, db, 1, &chain.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 || recs[2].Action != "audit.genesis" || recs[2].Seq != 1 || !recs[1].PreExisting || recs[0].Seq != 3 {
		t.Fatalf("org 1: %+v", recs)
	}
	if !strings.Contains(string(recs[2].Details), `"pre-existing"`) || !strings.Contains(string(recs[2].Details), `"pre_existing_rows": 2`) {
		t.Fatalf("genesis: %s", recs[2].Details)
	}
	for _, org := range []int{1, 2} {
		res, err := chain.VerifyOrg(ctx, db, org, "test")
		if err != nil || !res.OK {
			t.Fatalf("org %d: %+v %v", org, res, err)
		}
	}
	// New records continue the chain.
	insert(t, db, 1, 1, "logout")
	res, _ := chain.VerifyOrg(ctx, db, 1, "test")
	if !res.OK || res.HeadSeq != 4 {
		t.Fatalf("%+v", res)
	}
}

// A signed anchor checks out against the chain; changed, it does not; a
// purge keeps the chain verifiable and the anchor of the purged record.
func TestAnchorAndPurge(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	t.Setenv("JWT_SECRET", "test-secret-key-minimum-32-characters-long")
	insert(t, db, 8, 1, "tag.write")
	a, err := chain.MakeAnchor(ctx, db, 1, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if a.ExportedTo == "" || a.Digest.Seq != 8 {
		t.Fatalf("anchor %+v", a)
	}
	c, err := chain.CheckAnchor(ctx, db, a)
	if err != nil || !c.OK || !c.SignatureValid {
		t.Fatalf("anchor check %+v %v", c, err)
	}
	forged := *a
	forged.Digest.Hash = strings.Repeat("a", 64)
	if c, _ := chain.CheckAnchor(ctx, db, &forged); c.OK || c.SignatureValid {
		t.Fatalf("a changed anchor passed: %+v", c)
	}
	insert(t, db, 4, 1, "tag.write")
	n, err := chain.Purge(ctx, db, 1, 5, 1, "sha")
	if err != nil || n != 5 {
		t.Fatalf("purge: %d %v", n, err)
	}
	res, err := chain.VerifyOrg(ctx, db, 1, "test")
	if err != nil || !res.OK || res.PurgedThroughSeq != 5 || res.HeadSeq != 13 {
		t.Fatalf("after the purge: %+v %v", res, err)
	}
	if c, _ := chain.CheckAnchor(ctx, db, a); !c.OK {
		t.Fatalf("anchor after the purge: %+v", c)
	}
	if _, err := chain.Purge(ctx, db, 1, 13, 1, "sha"); err == nil {
		t.Fatal("the head was purged")
	}
}
