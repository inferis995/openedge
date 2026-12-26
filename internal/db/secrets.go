package db

import (
	"context"
	"database/sql"
	"fmt"
	"log"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// SealedColumns are the secrets kept with crypto.Seal: a copy of the database,
// a backup or a read replica does not give them away without the
// ENCRYPTION_KEY. Read one with crypto.Open.
var SealedColumns = []struct{ Table, Key, Column string }{
	{"org_mqtt_credentials", "org_id", "password"},
	{"org_mqtt_credentials", "org_id", "ui_password"},
	{"users", "id", "totp_secret"},
	{"webhooks", "id", "secret"},
}

// sealSecrets encrypts what was stored before its column was encrypted, or
// while the installation had no ENCRYPTION_KEY. It is a change of data and not
// of the schema: one that fails is logged and tried at the next start, and the
// value is read as it is until then.
func sealSecrets(ctx context.Context, conn *sql.Conn) {
	// An invitation's link opens an account: only its digest is kept, like the
	// password reset's. The link sent before goes on working. A digest needs no
	// key.
	if _, err := conn.ExecContext(ctx, `UPDATE user_invites
		SET token = 'sha256:' || encode(sha256(convert_to(token, 'UTF8')), 'hex') WHERE token NOT LIKE 'sha256:%'`); err != nil {
		log.Printf("Warning: hashing the invitations' tokens: %v", err)
	}
	if !crypto.KeyConfigured() {
		return
	}
	for _, c := range SealedColumns {
		n, err := sealColumn(ctx, conn, c.Table, c.Key, c.Column)
		if err != nil {
			log.Printf("Warning: encrypting %s.%s: %v", c.Table, c.Column, err)
		}
		if n > 0 {
			log.Printf("[DB] %s.%s: %d values encrypted", c.Table, c.Column, n)
		}
	}
}

func sealColumn(ctx context.Context, conn *sql.Conn, table, key, column string) (int, error) {
	// The names come from SealedColumns, not from a request.
	rows, err := conn.QueryContext(ctx, fmt.Sprintf(
		`SELECT %[2]s, %[3]s FROM %[1]s WHERE %[3]s <> '' AND %[3]s NOT LIKE 'enc:v1:%%'`, table, key, column)) //nolint:gosec // see above
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	plain := map[int]string{}
	for rows.Next() {
		var id int
		var v string
		if err = rows.Scan(&id, &v); err != nil {
			return 0, err
		}
		plain[id] = v
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for id, v := range plain {
		sealed, serr := crypto.Seal(v)
		if serr != nil {
			return n, serr
		}
		// Not if someone has changed it in the meantime.
		if _, err = conn.ExecContext(ctx, fmt.Sprintf(`UPDATE %[1]s SET %[3]s = $1 WHERE %[2]s = $2 AND %[3]s = $3`,
			table, key, column), sealed, id, v); err != nil { //nolint:gosec // see above
			return n, err
		}
		n++
	}
	return n, nil
}
