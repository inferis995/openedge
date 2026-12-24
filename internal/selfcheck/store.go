package selfcheck

import (
	"context"
	"database/sql"
	"time"
)

// DBStore keeps the problems in system_problems (internal/db/selfcheck.go).
// Node tells the servers of an active/standby pair apart: a disk full on one
// is not a disk full on the other. "" on a single server.
type DBStore struct {
	DB   *sql.DB
	Node string
}

const storeTimeout = 5 * time.Second

const problemColumns = `key, severity, value, message, started_at, resolved_at, told`

// Open returns the problems not over yet.
func (s *DBStore) Open(ctx context.Context) ([]Problem, error) {
	return s.query(ctx, `SELECT `+problemColumns+` FROM system_problems
		WHERE node = $1 AND resolved_at IS NULL ORDER BY started_at`, s.Node)
}

// Recent returns the latest problems that are over, the newest first.
func (s *DBStore) Recent(ctx context.Context, limit int) ([]Problem, error) {
	return s.query(ctx, `SELECT `+problemColumns+` FROM system_problems
		WHERE node = $1 AND resolved_at IS NOT NULL ORDER BY started_at DESC LIMIT $2`, s.Node, limit)
}

func (s *DBStore) query(ctx context.Context, q string, args ...any) ([]Problem, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Problem{}
	for rows.Next() {
		var p Problem
		if err := rows.Scan(&p.Key, &p.Severity, &p.Value, &p.Message, &p.StartedAt, &p.ResolvedAt, &p.told); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Save writes a problem, new or changed.
func (s *DBStore) Save(ctx context.Context, p *Problem) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO system_problems (node, key, severity, value, message, started_at, resolved_at, told)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (node, key, started_at) DO UPDATE SET severity = EXCLUDED.severity,
			value = EXCLUDED.value, message = EXCLUDED.message, resolved_at = EXCLUDED.resolved_at, told = EXCLUDED.told`,
		s.Node, p.Key, p.Severity, p.Value, p.Message, p.StartedAt, p.ResolvedAt, p.told)
	return err
}
