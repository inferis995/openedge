package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"filippo.io/age"
)

// What the operations leave in the database: backup_runs has every one of
// them, backup_catalog the files, backup_audit who did what to them.

func (e *Engine) insertRun(ctx context.Context, j *Job) (int64, error) {
	if err := e.failInterrupted(ctx); err != nil {
		return 0, err
	}
	var id int64
	err := e.DB.QueryRowContext(ctx, `
		INSERT INTO backup_runs (kind, status, started_at, filename, node, requested_by)
		VALUES ($1, 'running', $2, $3, $4, $5) RETURNING id`,
		j.Kind, j.StartedAt, j.Filename, e.Node, j.RequestedBy).Scan(&id)
	return id, err
}

// failInterrupted closes the operations that a power cut, or a process killed,
// stopped half way. The caller holds the lock: whoever was "running" is not any
// more.
func (e *Engine) failInterrupted(ctx context.Context) error {
	rows, err := e.DB.QueryContext(ctx, `UPDATE backup_runs SET status = 'failed', finished_at = NOW(),
		message = 'interrupted: the server stopped before the end' WHERE status = 'running' RETURNING kind, COALESCE(filename, '')`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind, file string
		if err := rows.Scan(&kind, &file); err != nil {
			return err
		}
		log.Printf("[BACKUP] %s %s: interrupted, the server stopped before the end", kind, file)
		switch kind {
		case KindScheduled:
			e.notify("critical", "Backup automatico INTERROTTO: il server si è fermato prima della fine. Viene ritentato da solo; finché non riesce, l'ultimo backup buono è quello precedente.")
		case KindRestore:
			e.notify("critical", fmt.Sprintf("Ripristino INTERROTTO: il server si è fermato mentre ripristinava %s. Il database in uso è rimasto quello di prima: il ripristino va ripetuto.", file))
		}
	}
	return rows.Err()
}

func (e *Engine) finishRun(ctx context.Context, j *Job) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := e.DB.ExecContext(ctx, `
		UPDATE backup_runs SET status = $2, finished_at = $3, filename = $4, size_bytes = $5, message = $6, report = $7
		WHERE id = $1`,
		j.ID, j.Status, j.FinishedAt, j.Filename, j.SizeBytes, j.Message, marshal(j.Report)); err != nil {
		log.Printf("[BACKUP] recording how the operation ended: %v", err)
	}
	e.Record(ctx, j.Kind+"_"+j.Status, j.Filename, j.RequestedBy, "", j.Message)
}

// Record writes a line of the backup's own audit.
func (e *Engine) Record(ctx context.Context, action, file, user, ip, details string) {
	if _, err := e.DB.ExecContext(ctx, `INSERT INTO backup_audit (action, filename, user_email, ip_addr, details) VALUES ($1, $2, $3, $4, $5)`,
		action, file, user, ip, details); err != nil {
		log.Printf("[BACKUP] audit: %v", err)
	}
}

const runColumns = `id, kind, status, started_at, finished_at, COALESCE(filename, ''), COALESCE(size_bytes, 0),
	COALESCE(message, ''), report, node, requested_by`

func scanRun(row interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	var end sql.NullTime
	var report []byte
	if err := row.Scan(&j.ID, &j.Kind, &j.Status, &j.StartedAt, &end, &j.Filename, &j.SizeBytes, &j.Message, &report, &j.Node, &j.RequestedBy); err != nil {
		return nil, err
	}
	if end.Valid {
		j.FinishedAt = &end.Time
	}
	if len(report) > 0 {
		_ = json.Unmarshal(report, &j.Report)
	}
	return &j, nil
}

// lastRun is the last run that ended and satisfies where (a literal), nil
// when there is none.
func (e *Engine) lastRun(ctx context.Context, where string) (*Job, error) {
	j, err := scanRun(e.DB.QueryRowContext(ctx, `SELECT `+runColumns+` FROM backup_runs
		WHERE status <> 'running' AND started_at < NOW() + INTERVAL '1 hour' AND `+where+` ORDER BY started_at DESC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return j, err
}

// Runs lists the last operations, the newest first.
func (e *Engine) Runs(ctx context.Context, limit int) ([]*Job, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT `+runColumns+` FROM backup_runs ORDER BY started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []*Job{}
	for rows.Next() {
		j, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (e *Engine) catalog(ctx context.Context, m *made, kind string) error {
	_, err := e.DB.ExecContext(ctx, `
		INSERT INTO backup_catalog (filename, size_bytes, sha256, encrypted, kind, node, db_bytes, raw_bytes, row_count, timescaledb_version, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (filename) DO UPDATE SET size_bytes = EXCLUDED.size_bytes, sha256 = EXCLUDED.sha256, encrypted = EXCLUDED.encrypted,
			kind = EXCLUDED.kind, node = EXCLUDED.node, db_bytes = EXCLUDED.db_bytes, raw_bytes = EXCLUDED.raw_bytes,
			row_count = EXCLUDED.row_count, timescaledb_version = EXCLUDED.timescaledb_version, deleted_at = NULL`,
		m.Name, m.Size, m.SHA256, m.Encrypted, kind, e.Node, m.DBBytes, m.Info.RawBytes, m.Info.Rows, m.Info.TimescaleVersion, e.now())
	return err
}

// sizeOfSource is the size of the database a backup was made from, 0 when the
// catalog does not know it.
func (e *Engine) sizeOfSource(ctx context.Context, name string) int64 {
	var n sql.NullInt64
	_ = e.DB.QueryRowContext(ctx, `SELECT db_bytes FROM backup_catalog WHERE filename = $1`, name).Scan(&n)
	return n.Int64
}

// file is a backup in the folder.
type file struct {
	name string
	size int64
	at   time.Time // when it was made
}

// files lists the backups in the folder, the newest first.
func (e *Engine) files() ([]file, error) {
	entries, err := os.ReadDir(e.Dir)
	if err != nil {
		return nil, err
	}
	var out []file
	for _, d := range entries {
		if d.IsDir() || !IsBackupName(d.Name()) {
			continue
		}
		st, err := d.Info()
		if err != nil {
			continue
		}
		f := file{name: d.Name(), size: st.Size(), at: st.ModTime()}
		// The date in the name survives a copy, the file's own does not.
		if t, err := nameTime(d.Name()); err == nil && t.Before(e.now().Add(24*time.Hour)) {
			f.at = t
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.After(out[j].at) })
	return out, nil
}

// nameTime is the date in the name of a backup.
func nameTime(name string) (time.Time, error) {
	m := backupName.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, ErrBadName
	}
	if m[2] != "" {
		return time.ParseInLocation(stampLayout, m[2], Location())
	}
	return time.ParseInLocation("20060102-150405", m[3], time.UTC)
}

// Reconcile makes the catalog say what is in this server's folder: files of
// scripts/backup.sh, of an earlier release or put back by hand appear, files
// that are gone disappear.
func (e *Engine) Reconcile(ctx context.Context) error {
	files, err := e.files()
	if err != nil {
		return err
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT filename, node FROM backup_catalog WHERE deleted_at IS NULL AND node IN ('', $1)`, e.Node)
	if err != nil {
		return err
	}
	known := map[string]string{}
	for rows.Next() {
		var n, node string
		if err := rows.Scan(&n, &node); err != nil {
			_ = rows.Close()
			return err
		}
		known[n] = node
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, f := range files {
		if node, ok := known[f.name]; ok && node == e.Node {
			delete(known, f.name)
			continue
		}
		delete(known, f.name)
		if _, err := e.DB.ExecContext(ctx, `
			INSERT INTO backup_catalog (filename, size_bytes, sha256, encrypted, kind, node, created_at) VALUES ($1, $2, $3, $4, 'file', $5, $6)
			ON CONFLICT (filename) DO UPDATE SET size_bytes = EXCLUDED.size_bytes, node = EXCLUDED.node, deleted_at = NULL,
				raw_bytes = CASE WHEN backup_catalog.size_bytes = EXCLUDED.size_bytes THEN backup_catalog.raw_bytes END,
				tested_at = CASE WHEN backup_catalog.size_bytes = EXCLUDED.size_bytes THEN backup_catalog.tested_at END`,
			f.name, f.size, readChecksum(filepath.Join(e.Dir, f.name)), isEncryptedName(f.name), e.Node, f.at); err != nil {
			return err
		}
	}
	for n := range known {
		if _, err := e.DB.ExecContext(ctx, `UPDATE backup_catalog SET deleted_at = NOW() WHERE filename = $1`, n); err != nil {
			return err
		}
	}
	return nil
}

// Entry is a backup of the catalog.
type Entry struct {
	ID               int64      `json:"id"`
	Filename         string     `json:"filename"`
	SizeBytes        int64      `json:"size_bytes"`
	SHA256           string     `json:"sha256"`
	Encrypted        bool       `json:"encrypted"`
	Kind             string     `json:"kind"` // scheduled, manual, file (found in the folder)
	Node             string     `json:"node,omitempty"`
	Here             bool       `json:"here"` // on this server's disk
	DBBytes          int64      `json:"db_bytes,omitempty"`
	Rows             int64      `json:"row_count,omitempty"`
	TimescaleVersion string     `json:"timescaledb_version,omitempty"`
	Storage          string     `json:"storage"`
	S3Key            *string    `json:"s3_key"`
	CreatedAt        time.Time  `json:"created_at"`
	TestedAt         *time.Time `json:"tested_at,omitempty"`
}

// List gives the backups, the newest first.
func (e *Engine) List(ctx context.Context) ([]Entry, error) {
	rows, err := e.DB.QueryContext(ctx, `
		SELECT id, filename, size_bytes, COALESCE(sha256, ''), encrypted, kind, node, COALESCE(db_bytes, 0), COALESCE(row_count, 0),
		       COALESCE(timescaledb_version, ''), storage, s3_key, created_at, tested_at
		FROM backup_catalog WHERE deleted_at IS NULL ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Entry{}
	for rows.Next() {
		var b Entry
		if err := rows.Scan(&b.ID, &b.Filename, &b.SizeBytes, &b.SHA256, &b.Encrypted, &b.Kind, &b.Node, &b.DBBytes, &b.Rows,
			&b.TimescaleVersion, &b.Storage, &b.S3Key, &b.CreatedAt, &b.TestedAt); err != nil {
			return nil, err
		}
		b.Here = b.Node == e.Node
		out = append(out, b)
	}
	return out, rows.Err()
}

// Path is where the backup called name is on this server's disk.
func (e *Engine) Path(name string) (string, error) {
	p, err := resolve(e.Dir, name)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return "", ErrNoBackup
	}
	return p, nil
}

// ErrLastBackup is the refusal to delete the only good backup there is.
var ErrLastBackup = errors.New("no other backup here is known to be good: make another one before deleting this")

// Delete removes a backup from the folder. The copy off site stays.
func (e *Engine) Delete(ctx context.Context, name string) error {
	p, err := e.Path(name)
	if err != nil {
		return err
	}
	good, err := e.goodBesides(ctx, name)
	if err != nil {
		return err
	}
	if !good {
		return ErrLastBackup
	}
	return e.remove(ctx, p)
}

// goodBesides says whether the folder has another backup than name that can be
// relied on. The name of a file is no proof: those this server verified are
// known, the others are read, which takes as long as they are large.
func (e *Engine) goodBesides(ctx context.Context, name string) (bool, error) {
	files, err := e.files()
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if f.name == name {
			continue
		}
		var verified bool
		if err := e.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM backup_catalog WHERE filename = $1 AND size_bytes = $2 AND node = $3
			AND deleted_at IS NULL AND (raw_bytes > 0 OR tested_at IS NOT NULL))`, f.name, f.size, e.Node).Scan(&verified); err != nil {
			return false, err
		}
		if verified {
			return true, nil
		}
	}
	for _, f := range files {
		if f.name == name {
			continue
		}
		path := filepath.Join(e.Dir, f.name)
		if want := readChecksum(path); want != "" { // written once the file was
			if sum, err := Checksum(path); err == nil && sum == want {
				return true, nil
			}
		} else if _, err := Inspect(path, ""); err == nil {
			return true, nil
		}
	}
	return false, nil
}

func (e *Engine) remove(ctx context.Context, path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(path + extChecksum)
	_, err := e.DB.ExecContext(ctx, `UPDATE backup_catalog SET deleted_at = NOW() WHERE filename = $1`, filepath.Base(path))
	return err
}

// applyRetention removes the files older than days. It runs only after just,
// a backup that was read back in full, and touches neither that nor the newest
// file, whatever their age: the last good backup is never the one deleted.
func (e *Engine) applyRetention(ctx context.Context, days int, just string) error {
	files, err := e.files()
	if err != nil {
		return err
	}
	limit := e.now().AddDate(0, 0, -days)
	var failed []string
	for i, f := range files {
		if i == 0 || f.name == just || f.at.After(limit) {
			continue
		}
		if err := e.remove(ctx, filepath.Join(e.Dir, f.name)); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", f.name, err))
			continue
		}
		log.Printf("[BACKUP] %s removed: older than %d days", f.name, days)
	}
	if err := e.Reconcile(ctx); err != nil {
		failed = append(failed, err.Error())
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}
	return nil
}

// testable is the newest backup of this folder that this process can open:
// one that is not encrypted, or the encrypted one it made itself. Empty when
// the newest is neither, or there is none.
func (e *Engine) testable(ctx context.Context) (string, []age.Identity) {
	files, err := e.files()
	if err != nil || len(files) == 0 {
		return "", nil
	}
	name := files[0].name
	if !isEncryptedName(name) {
		return name, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.verifyName == name {
		return name, e.verifyIDs
	}
	return "", nil
}
