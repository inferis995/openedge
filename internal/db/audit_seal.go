package db

import (
	"context"
	"crypto/md5" //nolint:gosec // a fingerprint of our own DDL, not a protection
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"
)

// Sealing the audit records that were there before the chain.
//
// Installing the chain is quick and all or nothing: columns, functions and
// triggers, one transaction. Sealing the old records is not quick (a hash and
// an UPDATE each, a million of them on an old installation), so it is a job of
// its own, in batches: a batch is one short transaction, and audit_seal_state
// remembers how far it got, so a restart goes on from there. The order of the
// chain does not depend on any of this: the genesis record of each
// organization, the old records in id order, then the ones written while the
// sealer was at work.

// auditSealBatch is a batch; auditSealNow is how many old records are sealed
// before the start-up goes on: more than these are left for after it.
var (
	auditSealBatch = 2000
	auditSealNow   = 20000
)

// auditSealDDL runs before auditChainDDL, whose trigger reads the state.
var auditSealDDL = []string{
	// One row. through_id is the last record written before the chain,
	// cursor_id the last one sealed of those.
	`CREATE TABLE IF NOT EXISTS audit_seal_state (
		id          INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
		through_id  BIGINT NOT NULL,
		cursor_id   BIGINT NOT NULL DEFAULT 0,
		genesis     BOOLEAN NOT NULL DEFAULT false,
		done        BOOLEAN NOT NULL,
		installed   TEXT NOT NULL DEFAULT '',
		started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		finished_at TIMESTAMPTZ
	)`,
	// Once the old records are sealed there is no going back to a state in
	// which new ones are stored unsealed.
	`CREATE OR REPLACE FUNCTION audit_seal_guard() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF OLD.done AND (TG_OP = 'DELETE' OR NOT NEW.done) THEN
			RAISE EXCEPTION 'audit_seal_state: the audit trail is sealed' USING ERRCODE = '42501';
		END IF;
		RETURN CASE TG_OP WHEN 'DELETE' THEN OLD ELSE NEW END;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'audit_seal_guard' AND tgrelid = 'audit_seal_state'::regclass) THEN
			CREATE TRIGGER audit_seal_guard BEFORE UPDATE OR DELETE ON audit_seal_state FOR EACH ROW EXECUTE FUNCTION audit_seal_guard();
		END IF;
	END $$`,
}

// auditSealFunction runs after auditChainDDL: it is made of its functions.
//
// audit_seal_batch seals at most p_rows records and answers what comes next:
// above 0, more of the same; 0, only the last step, which is a call with
// p_finish; -1, nothing, ever. The last step waits for the records being
// written, seals what is left and closes the state, after which the trigger
// seals every record as it is written.
const auditSealFunction = `CREATE OR REPLACE FUNCTION audit_seal_batch(p_rows int, p_finish boolean) RETURNS bigint LANGUAGE plpgsql AS $$
	DECLARE
		st audit_seal_state%ROWTYPE;
		k int; cnt bigint; last bigint; n bigint := 0;
		rec record; r audit_logs%ROWTYPE;
		cur int; h_seq bigint; h_hash text;
		ids int[] := '{}'; orgs int[] := '{}'; seqs bigint[] := '{}'; prevs text[] := '{}'; hashes text[] := '{}';
	BEGIN
		IF p_finish THEN
			SELECT * INTO st FROM audit_seal_state WHERE id = 1 FOR UPDATE;
		ELSE
			SELECT * INTO st FROM audit_seal_state WHERE id = 1 FOR NO KEY UPDATE;
		END IF;
		IF NOT FOUND OR st.done THEN RETURN -1; END IF;
		PERFORM set_config('openedge.audit_seal', 'on', true);

		IF NOT st.genesis THEN
			FOR k, cnt IN
				SELECT o, count(*) FROM (
					SELECT COALESCE(org_id, audit_infer_org(user_id, username, details), 0) AS o
					FROM audit_logs WHERE id <= st.through_id AND hash IS NULL) t
				GROUP BY 1 ORDER BY 1
			LOOP
				IF NOT EXISTS (SELECT 1 FROM audit_chain_heads WHERE chain_org = k) THEN
					INSERT INTO audit_logs (org_id, username, action, ip_address, user_agent, details, success)
					VALUES (NULLIF(k, 0), 'system', 'audit.genesis', '0.0.0.0', 'openedge/migration',
						jsonb_build_object('note', 'pre-existing', 'pre_existing_rows', cnt), true);
				END IF;
			END LOOP;
			UPDATE audit_seal_state SET genesis = true WHERE id = 1;
			RETURN 1;
		END IF;

		IF p_finish THEN
			last := 9223372036854775807;
		ELSIF st.cursor_id < st.through_id THEN
			SELECT max(id) INTO last FROM (
				SELECT id FROM audit_logs WHERE id > st.cursor_id AND id <= st.through_id AND hash IS NULL ORDER BY id LIMIT p_rows) t;
			IF last IS NULL THEN
				UPDATE audit_seal_state SET cursor_id = through_id WHERE id = 1;
				RETURN 1; -- on to the records written since
			END IF;
		ELSE
			SELECT max(id) INTO last FROM (
				SELECT id FROM audit_logs WHERE id > st.through_id AND hash IS NULL ORDER BY id LIMIT p_rows) t;
			IF last IS NULL THEN RETURN 0; END IF;
		END IF;

		-- One organization after the other: a chain is one organization's, and
		-- its head is read and written once per batch.
		FOR rec IN
			SELECT a, o FROM (
				SELECT a, COALESCE(a.org_id, audit_infer_org(a.user_id, a.username, a.details)) AS o
				FROM audit_logs a WHERE a.id > CASE WHEN p_finish THEN 0 ELSE st.cursor_id END AND a.id <= last AND a.hash IS NULL) t
			ORDER BY COALESCE(o, 0), (a).id
		LOOP
			r := rec.a;
			IF cur IS DISTINCT FROM COALESCE(rec.o, 0) THEN
				IF cur IS NOT NULL THEN
					UPDATE audit_chain_heads SET seq = h_seq, hash = h_hash, updated_at = NOW() WHERE chain_org = cur;
				END IF;
				cur := COALESCE(rec.o, 0);
				INSERT INTO audit_chain_heads (chain_org, seq, hash) VALUES (cur, 0, repeat('0', 64)) ON CONFLICT DO NOTHING;
				SELECT seq, hash INTO h_seq, h_hash FROM audit_chain_heads WHERE chain_org = cur FOR UPDATE;
			END IF;
			r.org_id := rec.o;
			r.pre_existing := r.id <= st.through_id;
			r.chain_seq := h_seq + 1;
			r.prev_hash := h_hash;
			r.hash := audit_hash(r);
			ids := ids || r.id; orgs := orgs || r.org_id; seqs := seqs || r.chain_seq;
			prevs := prevs || r.prev_hash; hashes := hashes || r.hash;
			h_seq := r.chain_seq; h_hash := r.hash;
			n := n + 1;
		END LOOP;
		IF cur IS NOT NULL THEN
			UPDATE audit_chain_heads SET seq = h_seq, hash = h_hash, updated_at = NOW() WHERE chain_org = cur;
		END IF;
		UPDATE audit_logs a SET org_id = u.org, pre_existing = a.id <= st.through_id, chain_seq = u.seq, prev_hash = u.prev, hash = u.h
		FROM unnest(ids, orgs, seqs, prevs, hashes) AS u(id, org, seq, prev, h)
		WHERE a.id = u.id;

		IF p_finish THEN
			UPDATE audit_seal_state SET cursor_id = through_id, done = true, finished_at = NOW() WHERE id = 1;
			RETURN -1;
		END IF;
		IF st.cursor_id < st.through_id THEN
			UPDATE audit_seal_state SET cursor_id = last WHERE id = 1;
			RETURN n;
		END IF;
		RETURN CASE WHEN n < p_rows THEN 0 ELSE n END;
	END $$`

// auditChainGrants: whoever may write a record may do what the trigger does in
// their name. A server that does not own the tables was granted its rights on
// the ones there were at the time, and these two may be newer.
const auditChainGrants = `DO $$ DECLARE r record; BEGIN
		FOR r IN SELECT DISTINCT CASE a.grantee WHEN 0 THEN 'PUBLIC' ELSE quote_ident(pg_get_userbyid(a.grantee)) END AS who
			FROM pg_class c, aclexplode(c.relacl) a
			WHERE c.oid = 'audit_logs'::regclass AND a.privilege_type = 'INSERT' AND a.grantee <> c.relowner
		LOOP
			EXECUTE 'GRANT SELECT, INSERT, UPDATE ON audit_chain_heads TO ' || r.who;
			EXECUTE 'GRANT SELECT, UPDATE ON audit_seal_state TO ' || r.who;
		END LOOP;
	END $$`

// auditInstalled fingerprints the chain's functions as they are in the
// database: an older release started on it after this one puts its own back.
const auditInstalled = `SELECT COALESCE(md5(string_agg(p.proname || p.prosrc, '' ORDER BY p.proname)), '')
	FROM pg_proc p WHERE p.pronamespace = current_schema()::regnamespace AND p.proname IN ('audit_field', 'audit_canonical',
		'audit_hash', 'audit_infer_org', 'audit_chain_insert', 'audit_immutable', 'audit_no_truncate', 'audit_seal_guard',
		'audit_seal_batch', 'compliance_append_only')`

func migrateAuditChain(ctx context.Context, db Execer) error {
	if !auditChainInstalled(ctx, db) {
		if err := inTx(ctx, db, "install the audit chain", func(tx *sql.Tx) error { return installAuditChain(ctx, tx) }); err != nil {
			// The rest of the pack is created all the same. The empty state
			// tells the next attempt that it was this release, which stores its
			// records without the chain too: nothing is missing (auditGap).
			if _, serr := db.ExecContext(ctx, `DO $$ BEGIN
				IF to_regclass('esign_signatures') IS NULL THEN `+auditSealDDL[0]+`; END IF;
			END $$`); serr != nil {
				log.Printf("[DB] compliance: audit_seal_state: %v", serr)
			}
			return err
		}
	}
	for _, q := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_audit_logs_chain ON audit_logs ((COALESCE(org_id, 0)), chain_seq)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_logs_org_time ON audit_logs (org_id, created_at DESC)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] compliance: %v", err)
		}
	}

	var done, many bool
	if err := db.QueryRowContext(ctx, `
		SELECT done, NOT done AND $1::bigint < (SELECT count(*) FROM (SELECT 1 FROM audit_logs WHERE hash IS NULL LIMIT $1::bigint + 1) t)
		FROM audit_seal_state`, auditSealNow).Scan(&done, &many); err != nil {
		return err
	}
	if done {
		revokeAuditUpdate(ctx, db)
		return nil
	}
	if many {
		return inBackground(ctx, db, "audit trail: sealing the records written before the hash chain", sealAuditTrail)
	}
	return sealAuditBatches(func(finish bool) (n int64, err error) {
		err = inTx(ctx, db, "seal the audit records written before the chain", func(tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT audit_seal_batch($1, $2)`, auditSealBatch, finish).Scan(&n)
		})
		return n, err
	}, func() {}, func() { revokeAuditUpdate(ctx, db) })
}

// auditDDLVersion changes whenever the DDL does.
func auditDDLVersion() string {
	sum := md5.Sum([]byte(strings.Join(auditSealDDL, "") + strings.Join(auditChainDDL, "") + auditSealFunction + auditChainGrants)) //nolint:gosec // see the import
	return hex.EncodeToString(sum[:])
}

func auditChainInstalled(ctx context.Context, db Execer) bool {
	var there bool
	_ = db.QueryRowContext(ctx, `SELECT to_regclass('audit_seal_state') IS NOT NULL AND 3 = (
		SELECT count(*) FROM pg_trigger WHERE tgrelid = 'audit_logs'::regclass
		AND tgname IN ('audit_logs_chain', 'audit_logs_immutable', 'audit_logs_no_truncate'))`).Scan(&there)
	if !there {
		return false
	}
	var installed, now string
	_ = db.QueryRowContext(ctx, `SELECT COALESCE((SELECT installed FROM audit_seal_state), ''), (`+auditInstalled+`)`).Scan(&installed, &now)
	return installed == auditDDLVersion()+":"+now
}

// auditGap: the signatures are there, the chain is not, and it was not an
// attempt of this release that was stopped in between.
const auditGap = `SELECT to_regclass('esign_signatures') IS NOT NULL AND to_regclass('audit_seal_state') IS NULL AND NOT EXISTS (
	SELECT 1 FROM information_schema.columns
	WHERE table_schema = current_schema() AND table_name = 'audit_logs' AND column_name = 'hash')`

func installAuditChain(ctx context.Context, tx *sql.Tx) error {
	// No row may be written between the count of the old ones and the triggers.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE audit_logs IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	var gap bool
	if err := tx.QueryRowContext(ctx, auditGap).Scan(&gap); err != nil {
		return err
	}
	ddl := append(append(append([]string{}, auditSealDDL...), auditChainDDL...),
		auditSealFunction, auditChainGrants, `DROP FUNCTION IF EXISTS audit_seal_legacy()`)
	for _, q := range ddl {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", firstLine(q), err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO audit_seal_state (through_id, done)
		SELECT COALESCE((SELECT max(id) FROM audit_logs), 0), NOT EXISTS (SELECT 1 FROM audit_logs WHERE hash IS NULL)
		ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE audit_seal_state SET installed = $1 || ':' || (`+auditInstalled+`),
		done = done OR NOT EXISTS (SELECT 1 FROM audit_logs WHERE hash IS NULL)`, auditDDLVersion()); err != nil {
		return err
	}
	if gap {
		return recordAuditGap(ctx, tx)
	}
	return nil
}

// recordAuditGap leaves the trace of an upgrade that failed half way. A
// release that seals its records needs the chain's columns to write one; when
// that part of the upgrade failed (and only that part: the rest of the pack is
// there) every record since then was refused by the database and ended up in
// the server's log only. The trail says so itself, in every organization.
func recordAuditGap(ctx context.Context, tx *sql.Tx) error {
	var from sql.NullString
	_ = tx.QueryRowContext(ctx, `SELECT to_char(max(created_at), 'YYYY-MM-DD"T"HH24:MI:SS') FROM audit_logs`).Scan(&from)
	_, err := tx.ExecContext(ctx, `
		INSERT INTO audit_logs (org_id, username, action, ip_address, user_agent, details, success)
		SELECT o, 'system', 'audit.gap', '0.0.0.0', 'openedge/migration', jsonb_build_object(
			'note', 'an earlier upgrade was interrupted: some of what was done until this record may be missing here; the server log has the lines marked AUDIT',
			'last_record', $1::text), false
		FROM (SELECT id AS o FROM organizations UNION ALL SELECT NULL) t ORDER BY o NULLS FIRST`, from)
	if err == nil {
		log.Printf("[DB] compliance: an earlier upgrade had left the audit trail without its chain: repaired. "+
			"Changes made after %s may have no record; the trail says so (audit.gap)", from.String)
	}
	return err
}

// sealAuditBatches calls audit_seal_batch, through batch, until there is
// nothing left to seal.
func sealAuditBatches(batch func(finish bool) (int64, error), progress, done func()) error {
	for finish := false; ; {
		n, err := batch(finish)
		if err != nil {
			return err
		}
		if n < 0 {
			done()
			return nil
		}
		finish = n == 0
		progress()
	}
}

// sealAuditTrail is the sealing of a long history, after start-up.
func sealAuditTrail(ctx context.Context, conn *sql.Conn, report func(string)) error {
	began := time.Now()
	last := time.Time{}
	return sealAuditBatches(func(finish bool) (n int64, err error) {
		// An UPDATE of a few thousand rows; the wait is for a record being
		// written right now by a longer transaction.
		err = conn.QueryRowContext(ctx, `SELECT audit_seal_batch($1, $2)`, auditSealBatch, finish).Scan(&n)
		return n, err
	}, func() {
		if time.Since(last) < 2*time.Second {
			return
		}
		last = time.Now()
		var at, through int64
		if conn.QueryRowContext(ctx, `SELECT cursor_id, through_id FROM audit_seal_state`).Scan(&at, &through) == nil {
			report(fmt.Sprintf("record %d of %d", at, through))
		}
	}, func() {
		report("")
		log.Printf("[DB] compliance: the audit records written before the hash chain are sealed (%s)", time.Since(began).Round(time.Second))
		revokeAuditUpdate(ctx, connExecer{conn})
	})
}

// revokeAuditUpdate: a server role that is not a superuser also gives up
// UPDATE and TRUNCATE on the table once nothing is left to seal (DELETE stays,
// for the archived purge): the triggers are the protection, the privileges a
// second one. The owner or a superuser can grant them back, which is what the
// external anchoring is for (docs/modules/COMPLIANCE.md).
func revokeAuditUpdate(ctx context.Context, db Execer) {
	if _, err := optional(db, "a second protection: the triggers already refuse changes").ExecContext(ctx, `DO $$ BEGIN
		IF NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) AND has_table_privilege('audit_logs', 'UPDATE') THEN
			EXECUTE 'REVOKE UPDATE, TRUNCATE ON audit_logs FROM ' || quote_ident(current_user);
		END IF;
	END $$`); err != nil {
		log.Printf("[DB] compliance: revoking UPDATE on audit_logs: %v", err)
	}
}
