package db

import (
	"context"
	"log"
)

// renameSetting gives a setting another key, with the value it has. It runs
// before the seed, which would otherwise put the default under the new key.
func renameSetting(ctx context.Context, db Execer, from, to string) {
	if _, err := db.ExecContext(ctx, `
		UPDATE global_settings SET key = $2
		WHERE key = $1 AND NOT EXISTS (SELECT 1 FROM global_settings WHERE key = $2)`, from, to); err != nil {
		log.Printf("Warning: setting %s to %s: %v", from, to, err)
	}
}
