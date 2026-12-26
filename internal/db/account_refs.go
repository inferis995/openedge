package db

import (
	"context"
	"fmt"
	"log"
)

// accountRefs are the references that a deleted account or organization has to
// let go of, and what happens to the row that holds them.
var accountRefs = []struct{ table, column, target, action, code string }{
	{"users", "org_id", "organizations", "CASCADE", "c"},
	{"user_invites", "created_by", "users", "SET NULL", "n"},
	{"user_invites", "accepted_by", "users", "SET NULL", "n"},
	{"edge_releases", "published_by", "users", "SET NULL", "n"},
	{"org_update_approvals", "approved_by", "users", "SET NULL", "n"},
}

// migrateAccountReferences lets an account be deleted when it had invited
// somebody or approved an update (the reference refused it), and ends an
// organization's accounts with the organization.
func migrateAccountReferences(db Execer) {
	stmts := []string{`DO $$ BEGIN
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
			AND table_name = 'user_invites' AND column_name = 'created_by' AND is_nullable = 'NO') THEN
			ALTER TABLE user_invites ALTER COLUMN created_by DROP NOT NULL;
		END IF;
	END $$`}
	for _, r := range accountRefs {
		name := r.table + "_" + r.column + "_fkey"
		stmts = append(stmts, fmt.Sprintf(`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = '%[1]s'::regclass AND conname = '%[2]s' AND confdeltype = '%[3]s') THEN
			ALTER TABLE %[1]s DROP CONSTRAINT IF EXISTS %[2]s;
			ALTER TABLE %[1]s ADD CONSTRAINT %[2]s FOREIGN KEY (%[4]s) REFERENCES %[5]s(id) ON DELETE %[6]s;
		END IF;
	END $$`, r.table, name, r.code, r.column, r.target, r.action))
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			log.Printf("Warning: references to accounts: %v", err)
		}
	}
}
