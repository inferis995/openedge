package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/lib/pq"
)

// tablesToDump is every table pg_dump reads or locks.
const tablesToDump = `SELECT format('ONLY %I.%I', n.nspname, c.relname)
	FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
	WHERE c.relkind IN ('r', 'p') AND c.relpersistence <> 't'
	AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_' ORDER BY c.oid`

// errNewTables: a table was made between the list and the snapshot.
var errNewTables = errors.New("tables are being created")

// snapshot gives the moment the dump shows. pg_dump alone first takes its
// snapshot and then locks the tables, and in between TimescaleDB can compress a
// chunk: it empties the table with TRUNCATE, which every snapshot sees at once,
// and writes the values in another table, which the older snapshot does not
// see. The dump then has neither, without an error: whole days of history
// missing from a backup that looks good. So the tables are locked here first,
// and the snapshot, which pg_dump is given, is taken after.
//
// The returned function ends the transaction that holds both.
func (e *Engine) snapshot(ctx context.Context) (id string, release func(), err error) {
	d, err := e.Conn.open(e.Conn.Database)
	if err != nil {
		return "", nil, err
	}
	closeAll := func() { _ = d.Close() }
	// What waits for these locks is dealt with as if it waited for pg_dump
	// (giveWay). The transaction does nothing until pg_dump has finished.
	for _, set := range []string{
		`SET application_name = '` + dumpApp + `'`,
		`SET statement_timeout = 0`,
		`SET lock_timeout = '10min'`,
		`SET idle_in_transaction_session_timeout = 0`,
	} {
		if _, err = d.ExecContext(ctx, set); err != nil {
			closeAll()
			return "", nil, fmt.Errorf("preparing the dump: %w", err)
		}
	}
	for range 20 {
		var tx *sql.Tx
		if id, tx, err = lockAndSnapshot(ctx, d); err == nil {
			return id, func() { _ = tx.Rollback(); closeAll() }, nil
		}
		// 42P01: one of the list is gone.
		var pe *pq.Error
		if !errors.Is(err, errNewTables) && (!errors.As(err, &pe) || pe.Code != "42P01") {
			break
		}
	}
	closeAll()
	return "", nil, fmt.Errorf("locking the tables for the dump: %w", err)
}

func lockAndSnapshot(ctx context.Context, d *sql.DB) (id string, held *sql.Tx, err error) {
	tables, err := names(d.QueryContext(ctx, tablesToDump))
	if err != nil {
		return "", nil, err
	}
	tx, err := d.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	// LOCK does not take the snapshot of the transaction: the first query does.
	if len(tables) > 0 {
		if _, err = tx.ExecContext(ctx, `LOCK TABLE `+strings.Join(tables, ", ")+` IN ACCESS SHARE MODE`); err != nil {
			return "", nil, err
		}
	}
	if err = tx.QueryRowContext(ctx, `SELECT pg_export_snapshot()`).Scan(&id); err != nil {
		return "", nil, err
	}
	now, err := names(tx.QueryContext(ctx, tablesToDump))
	if err != nil {
		return "", nil, err
	}
	locked := make(map[string]bool, len(tables))
	for _, t := range tables {
		locked[t] = true
	}
	for _, t := range now {
		if !locked[t] {
			return "", nil, errNewTables
		}
	}
	return id, tx, nil
}

func names(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
