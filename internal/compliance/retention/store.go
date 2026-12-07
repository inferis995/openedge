package retention

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
)

// Errors a caller tells apart.
var (
	ErrInvalid  = errors.New("invalid")
	ErrNotFound = errors.New("not found")
)

// Store reads and writes the retention policies, holds, tag groups and
// archives. ArchiveDir, when set, receives the archives as files (kept out
// of the database); otherwise they are stored in it.
type Store struct {
	DB         *sql.DB
	ArchiveDir string
	Now        func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---- tag groups ----------------------------------------------------------

// TagGroup is a named set of tags (history policies and proofs).
type TagGroup struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	TagIDs []int  `json:"tag_ids"`
}

// Groups lists an organization's tag groups.
func (s *Store) Groups(ctx context.Context, org int) ([]TagGroup, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, tag_ids FROM compliance_tag_groups WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []TagGroup{}
	for rows.Next() {
		var g TagGroup
		var ids pq.Int64Array
		if err := rows.Scan(&g.ID, &g.Name, &ids); err != nil {
			return nil, err
		}
		g.TagIDs = ints(ids)
		out = append(out, g)
	}
	return out, rows.Err()
}

func ints(a pq.Int64Array) []int {
	out := make([]int, len(a))
	for i, v := range a {
		out[i] = int(v)
	}
	return out
}

// checkTags: every tag belongs to the organization.
func (s *Store) checkTags(ctx context.Context, org int, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	seen := map[int]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites si ON si.id = a.site_id WHERE si.org_id = $1 AND t.id = ANY($2)`,
		org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(seen) {
		return fmt.Errorf("%w: every tag must belong to the organization", ErrInvalid)
	}
	return nil
}

// SaveGroup creates (ID 0) or replaces a tag group.
func (s *Store) SaveGroup(ctx context.Context, org int, g *TagGroup) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || len(g.Name) > 120 {
		return fmt.Errorf("%w: a name of 1 to 120 characters", ErrInvalid)
	}
	if g.TagIDs == nil {
		g.TagIDs = []int{}
	}
	if err := s.checkTags(ctx, org, g.TagIDs); err != nil {
		return err
	}
	if g.ID == 0 {
		return s.DB.QueryRowContext(ctx, `INSERT INTO compliance_tag_groups (org_id, name, tag_ids) VALUES ($1, $2, $3) RETURNING id`,
			org, g.Name, pq.Array(g.TagIDs)).Scan(&g.ID)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE compliance_tag_groups SET name = $3, tag_ids = $4 WHERE id = $1 AND org_id = $2`,
		g.ID, org, g.Name, pq.Array(g.TagIDs))
	return affected(res, err)
}

// DeleteGroup removes a tag group no policy uses.
func (s *Store) DeleteGroup(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM compliance_tag_groups WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil && strings.Contains(err.Error(), "foreign key") {
		return fmt.Errorf("%w: a retention policy uses this group", ErrInvalid)
	}
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- policies ------------------------------------------------------------

// Policy keeps a class of data retainDays, then archives and deletes it.
type Policy struct {
	ID         int             `json:"id"`
	Name       string          `json:"name"`
	DataClass  string          `json:"data_class"`
	TagGroupID *int            `json:"tag_group_id,omitempty"`
	RetainDays int             `json:"retain_days"`
	Enabled    bool            `json:"enabled"`
	LastRunAt  *time.Time      `json:"last_run_at,omitempty"`
	LastResult json.RawMessage `json:"last_result,omitempty"`
	CreatedBy  string          `json:"created_by,omitempty"`
	OrgID      int             `json:"org_id"`
}

const policyColumns = `id, org_id, name, data_class, tag_group_id, retain_days, enabled, last_run_at, last_result, created_by`

func scanPolicy(sc interface{ Scan(...interface{}) error }) (Policy, error) {
	var p Policy
	var grp sql.NullInt64
	var last sql.NullTime
	var res []byte
	err := sc.Scan(&p.ID, &p.OrgID, &p.Name, &p.DataClass, &grp, &p.RetainDays, &p.Enabled, &last, &res, &p.CreatedBy)
	if grp.Valid {
		v := int(grp.Int64)
		p.TagGroupID = &v
	}
	if last.Valid {
		t := last.Time
		p.LastRunAt = &t
	}
	p.LastResult = res
	return p, err
}

// Policies lists an organization's policies (org 0: every organization's).
func (s *Store) Policies(ctx context.Context, org int) ([]Policy, error) {
	q := `SELECT ` + policyColumns + ` FROM retention_policies`
	args := []interface{}{}
	if org > 0 {
		q += ` WHERE org_id = $1`
		args = append(args, org)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY org_id, name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Policy{}
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Policy reads one policy of the organization.
func (s *Store) Policy(ctx context.Context, org, id int) (*Policy, error) {
	p, err := scanPolicy(s.DB.QueryRowContext(ctx, `SELECT `+policyColumns+` FROM retention_policies WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

// SavePolicy creates (ID 0) or replaces a policy.
func (s *Store) SavePolicy(ctx context.Context, org int, p *Policy, by string) error {
	p.Name = strings.TrimSpace(p.Name)
	switch {
	case p.Name == "" || len(p.Name) > 120:
		return fmt.Errorf("%w: a name of 1 to 120 characters", ErrInvalid)
	case p.DataClass != ClassHistory && p.DataClass != ClassAudit && p.DataClass != ClassReports:
		return fmt.Errorf("%w: data_class is history, audit or reports", ErrInvalid)
	case p.RetainDays < 1 || p.RetainDays > 36500:
		return fmt.Errorf("%w: retain_days is 1 to 36500", ErrInvalid)
	}
	if p.DataClass != ClassHistory {
		p.TagGroupID = nil
	}
	if p.TagGroupID != nil {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM compliance_tag_groups WHERE id = $1 AND org_id = $2)`,
			*p.TagGroupID, org).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: unknown tag group", ErrInvalid)
		}
	}
	if p.ID == 0 {
		err := s.DB.QueryRowContext(ctx, `INSERT INTO retention_policies (org_id, name, data_class, tag_group_id, retain_days, enabled, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, org, p.Name, p.DataClass, p.TagGroupID, p.RetainDays, p.Enabled, by).Scan(&p.ID)
		return uniqueErr(err)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE retention_policies SET name = $3, data_class = $4, tag_group_id = $5, retain_days = $6,
		enabled = $7, updated_at = NOW() WHERE id = $1 AND org_id = $2`, p.ID, org, p.Name, p.DataClass, p.TagGroupID, p.RetainDays, p.Enabled)
	return affected(res, uniqueErr(err))
}

func uniqueErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "unique") {
		return fmt.Errorf("%w: the name is already used", ErrInvalid)
	}
	return err
}

// DeletePolicy removes a policy (its archives stay).
func (s *Store) DeletePolicy(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM retention_policies WHERE id = $1 AND org_id = $2`, id, org)
	return affected(res, err)
}

// ---- legal holds ---------------------------------------------------------

const holdColumns = `id, name, data_class, tag_ids, from_time, to_time, reason, created_by, created_at, released_at, released_by`

func scanHold(sc interface{ Scan(...interface{}) error }) (Hold, error) {
	var h Hold
	var ids pq.Int64Array
	var from, to, rel sql.NullTime
	err := sc.Scan(&h.ID, &h.Name, &h.DataClass, &ids, &from, &to, &h.Reason, &h.CreatedBy, &h.CreatedAt, &rel, &h.ReleasedBy)
	h.TagIDs = ints(ids)
	if from.Valid {
		t := from.Time
		h.From = &t
	}
	if to.Valid {
		t := to.Time
		h.To = &t
	}
	if rel.Valid {
		t := rel.Time
		h.ReleasedAt = &t
	}
	return h, err
}

// Holds lists an organization's legal holds (active only, or all).
func (s *Store) Holds(ctx context.Context, org int, all bool) ([]Hold, error) {
	q := `SELECT ` + holdColumns + ` FROM legal_holds WHERE org_id = $1`
	if !all {
		q += ` AND released_at IS NULL`
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY created_at DESC, id DESC`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Hold{}
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// CreateHold places a legal hold.
func (s *Store) CreateHold(ctx context.Context, org int, h *Hold, by string) error {
	h.Name = strings.TrimSpace(h.Name)
	switch {
	case h.Name == "" || len(h.Name) > 200:
		return fmt.Errorf("%w: a name of 1 to 200 characters", ErrInvalid)
	case h.DataClass != ClassHistory && h.DataClass != ClassAudit && h.DataClass != ClassReports && h.DataClass != ClassAll:
		return fmt.Errorf("%w: data_class is history, audit, reports or all", ErrInvalid)
	case h.From != nil && h.To != nil && !h.From.Before(*h.To):
		return fmt.Errorf("%w: from must be before to", ErrInvalid)
	}
	if h.TagIDs == nil {
		h.TagIDs = []int{}
	}
	if err := s.checkTags(ctx, org, h.TagIDs); err != nil {
		return err
	}
	return s.DB.QueryRowContext(ctx, `INSERT INTO legal_holds (org_id, name, data_class, tag_ids, from_time, to_time, reason, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id, created_at`,
		org, h.Name, h.DataClass, pq.Array(h.TagIDs), h.From, h.To, h.Reason, by).Scan(&h.ID, &h.CreatedAt)
}

// ReleaseHold ends a legal hold (it stays listed).
func (s *Store) ReleaseHold(ctx context.Context, org, id int, by string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE legal_holds SET released_at = NOW(), released_by = $3
		WHERE id = $1 AND org_id = $2 AND released_at IS NULL`, id, org, by)
	return affected(res, err)
}

// ---- archives ------------------------------------------------------------

// Archive is an archive's entry.
type Archive struct {
	ID          int64           `json:"id"`
	OrgID       int             `json:"org_id"`
	PolicyID    *int            `json:"policy_id,omitempty"`
	DataClass   string          `json:"data_class"`
	CreatedAt   time.Time       `json:"created_at"`
	RangeTo     *time.Time      `json:"range_to,omitempty"`
	Rows        int64           `json:"rows"`
	DeletedRows int64           `json:"deleted_rows"`
	SHA256      string          `json:"sha256"`
	SizeBytes   int64           `json:"size_bytes"`
	Path        string          `json:"path,omitempty"`
	Manifest    json.RawMessage `json:"manifest,omitempty"`
	Signature   string          `json:"signature,omitempty"`
}

// Archives lists an organization's archives, newest first.
func (s *Store) Archives(ctx context.Context, org int) ([]Archive, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, org_id, policy_id, data_class, created_at, range_to, rows, deleted_rows, sha256, size_bytes, path
		FROM compliance_archives WHERE org_id = $1 ORDER BY created_at DESC, id DESC LIMIT 500`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Archive{}
	for rows.Next() {
		var a Archive
		var pid sql.NullInt64
		var to sql.NullTime
		if err := rows.Scan(&a.ID, &a.OrgID, &pid, &a.DataClass, &a.CreatedAt, &to, &a.Rows, &a.DeletedRows, &a.SHA256, &a.SizeBytes, &a.Path); err != nil {
			return nil, err
		}
		if pid.Valid {
			v := int(pid.Int64)
			a.PolicyID = &v
		}
		if to.Valid {
			t := to.Time
			a.RangeTo = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ArchiveContent reads an archive's bytes (from the database or its file).
func (s *Store) ArchiveContent(ctx context.Context, org int, id int64) ([]byte, *Archive, error) {
	var a Archive
	var content []byte
	err := s.DB.QueryRowContext(ctx, `SELECT id, org_id, data_class, sha256, path, content, manifest, signature
		FROM compliance_archives WHERE id = $1 AND org_id = $2`, id, org).
		Scan(&a.ID, &a.OrgID, &a.DataClass, &a.SHA256, &a.Path, &content, &a.Manifest, &a.Signature)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if content == nil && a.Path != "" {
		content, err = os.ReadFile(a.Path) // #nosec G304 -- a path this server wrote
		if err != nil {
			return nil, nil, fmt.Errorf("archive file: %w", err)
		}
	}
	return content, &a, nil
}

// saveArchive stores an archive inside tx: as a file under ArchiveDir
// when it is set, in the database otherwise.
func (s *Store) saveArchive(ctx context.Context, tx *sql.Tx, m *Manifest, data []byte, sha, sig string, policyID int, rangeTo time.Time, deleted int64) (int64, error) {
	path := ""
	var content []byte
	if s.ArchiveDir != "" {
		dir := filepath.Join(s.ArchiveDir, fmt.Sprintf("org-%d", m.OrgID))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return 0, err
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%s-%s.zip", s.now().UTC().Format("20060102T150405Z"), m.DataClass, sha[:12]))
		if err := os.WriteFile(path, data, 0o640); err != nil {
			return 0, err
		}
	} else {
		content = data
	}
	raw, _ := json.Marshal(m)
	var pid interface{}
	if policyID > 0 {
		pid = policyID
	}
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO compliance_archives (org_id, policy_id, data_class, range_to, rows, deleted_rows,
		manifest, signature, sha256, size_bytes, content, path) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		m.OrgID, pid, m.DataClass, rangeTo, m.Rows, deleted, raw, sig, sha, len(data), content, path).Scan(&id)
	return id, err
}

// ---- running a policy ----------------------------------------------------

// RunResult is what one run of a policy did.
type RunResult struct {
	PolicyID  int    `json:"policy_id"`
	DataClass string `json:"data_class"`
	Cutoff    string `json:"cutoff"`
	Archived  int64  `json:"archived"`
	Deleted   int64  `json:"deleted"`
	ArchiveID int64  `json:"archive_id,omitempty"`
	Held      []int  `json:"holds_respected"`
	Note      string `json:"note,omitempty"`
}

// Run applies a policy now: it archives what is older than the policy
// allows and no hold covers, then deletes it, recording the run.
func (s *Store) Run(ctx context.Context, p *Policy) (*RunResult, error) {
	holds, err := s.Holds(ctx, p.OrgID, false)
	if err != nil {
		return nil, err
	}
	cutoff := Cutoff(s.now(), p.RetainDays)
	res := &RunResult{PolicyID: p.ID, DataClass: p.DataClass, Cutoff: cutoff.UTC().Format(time.RFC3339), Held: []int{}}
	for i := range holds {
		if holds[i].DataClass == p.DataClass || holds[i].DataClass == ClassAll {
			res.Held = append(res.Held, holds[i].ID)
		}
	}
	m := &Manifest{OrgID: p.OrgID, DataClass: p.DataClass, PolicyID: p.ID, PolicyName: p.Name, RetainDays: p.RetainDays,
		Cutoff: res.Cutoff, HoldsRespected: res.Held, CreatedAt: s.now().UTC().Format(time.RFC3339)}
	switch p.DataClass {
	case ClassHistory:
		err = s.runHistory(ctx, p, cutoff, holds, m, res)
	case ClassReports:
		err = s.runReports(ctx, p, cutoff, holds, m, res)
	case ClassAudit:
		err = s.runAudit(ctx, p, cutoff, holds, m, res)
	default:
		err = fmt.Errorf("%w: unknown class", ErrInvalid)
	}
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(res)
	_, _ = s.DB.ExecContext(ctx, `UPDATE retention_policies SET last_run_at = NOW(), last_result = $2 WHERE id = $1`, p.ID, raw)
	return res, nil
}

// policyTags are the tags a history policy covers: its group's, or every
// tag of the organization.
func (s *Store) policyTags(ctx context.Context, p *Policy) ([]int, error) {
	q := `SELECT t.id FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites si ON si.id = a.site_id WHERE si.org_id = $1`
	args := []interface{}{p.OrgID}
	if p.TagGroupID != nil {
		q += ` AND t.id IN (SELECT unnest(tag_ids) FROM compliance_tag_groups WHERE id = $2 AND org_id = $1)`
		args = append(args, *p.TagGroupID)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func timeCond(col string, iv Interval, args *[]interface{}) string {
	var parts []string
	if !iv.From.IsZero() {
		*args = append(*args, iv.From)
		parts = append(parts, col+" >= $"+strconv.Itoa(len(*args)))
	}
	if !iv.To.IsZero() {
		*args = append(*args, iv.To)
		parts = append(parts, col+" < $"+strconv.Itoa(len(*args)))
	}
	if len(parts) == 0 {
		return "true"
	}
	return strings.Join(parts, " AND ")
}

// runHistory deletes, tag by tag, what may go, keeping each deleted row
// (DELETE … RETURNING): the archive holds exactly what was deleted, in the
// transaction that deletes it.
func (s *Store) runHistory(ctx context.Context, p *Policy, cutoff time.Time, holds []Hold, m *Manifest, res *RunResult) error {
	tags, err := s.policyTags(ctx, p)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var files []archiveFile
	for _, tag := range tags {
		ivs := PurgeIntervals(ClassHistory, tag, cutoff, holds)
		if len(ivs) == 0 {
			continue
		}
		args := []interface{}{tag}
		var conds []string
		for _, iv := range ivs {
			conds = append(conds, "("+timeCond("time", iv, &args)+")")
		}
		rows, qerr := tx.QueryContext(ctx, `DELETE FROM tag_history h WHERE tag_id = $1 AND (`+strings.Join(conds, " OR ")+`)
			RETURNING row_to_json(h)::text`, args...)
		if qerr != nil {
			return qerr
		}
		var buf bytes.Buffer
		var n int64
		for rows.Next() {
			var line string
			if serr := rows.Scan(&line); serr != nil {
				_ = rows.Close()
				return serr
			}
			buf.WriteString(line)
			buf.WriteByte('\n')
			n++
		}
		cerr := rows.Err()
		_ = rows.Close()
		if cerr != nil {
			return cerr
		}
		if n > 0 {
			files = append(files, archiveFile{name: fmt.Sprintf("tag_history-%d.jsonl", tag), data: buf.Bytes(), rows: n})
			res.Deleted += n
		}
	}
	if len(files) == 0 {
		res.Note = "nothing older than the policy outside the holds"
		return nil
	}
	data, sha, sig, err := BuildArchive(m, files)
	if err != nil {
		return err
	}
	if res.ArchiveID, err = s.saveArchive(ctx, tx, m, data, sha, sig, p.ID, cutoff, res.Deleted); err != nil {
		return err
	}
	res.Archived = m.Rows
	return tx.Commit()
}

// runReports archives the generated reports (their files) and removes them.
func (s *Store) runReports(ctx context.Context, p *Policy, cutoff time.Time, holds []Hold, m *Manifest, res *RunResult) error {
	ivs := PurgeIntervals(ClassReports, 0, cutoff, holds)
	if len(ivs) == 0 {
		res.Note = "everything is held"
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	args := []interface{}{p.OrgID}
	var conds []string
	for _, iv := range ivs {
		conds = append(conds, "("+timeCond("created_at", iv, &args)+")")
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id, row_to_json(a)::text FROM report_archive a WHERE org_id = $1 AND (`+
		strings.Join(conds, " OR ")+`) ORDER BY id FOR UPDATE`, args...)
	if err != nil {
		return err
	}
	var ids []int64
	var index bytes.Buffer
	for rows.Next() {
		var id int64
		var line string
		if err = rows.Scan(&id, &line); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
		index.WriteString(line)
		index.WriteByte('\n')
	}
	cerr := rows.Err()
	_ = rows.Close()
	if cerr != nil {
		return cerr
	}
	if len(ids) == 0 {
		res.Note = "no report older than the policy outside the holds"
		return nil
	}
	files := []archiveFile{{name: "report_archive.jsonl", data: index.Bytes(), rows: int64(len(ids))}}
	frows, err := tx.QueryContext(ctx, `SELECT archive_id, format, content FROM report_files WHERE archive_id = ANY($1) ORDER BY archive_id, format`, pq.Array(ids))
	if err != nil {
		return err
	}
	for frows.Next() {
		var id int64
		var format string
		var content []byte
		if err = frows.Scan(&id, &format, &content); err != nil {
			_ = frows.Close()
			return err
		}
		files = append(files, archiveFile{name: fmt.Sprintf("report-%d.%s", id, format), data: content, rows: 0})
	}
	cerr = frows.Err()
	_ = frows.Close()
	if cerr != nil {
		return cerr
	}
	r, err := tx.ExecContext(ctx, `DELETE FROM report_archive WHERE org_id = $1 AND id = ANY($2)`, p.OrgID, pq.Array(ids))
	if err != nil {
		return err
	}
	res.Deleted, _ = r.RowsAffected()
	data, sha, sig, err := BuildArchive(m, files)
	if err != nil {
		return err
	}
	if res.ArchiveID, err = s.saveArchive(ctx, tx, m, data, sha, sig, p.ID, cutoff, res.Deleted); err != nil {
		return err
	}
	res.Archived = m.Rows
	return tx.Commit()
}

// runAudit archives the oldest records of the organization's chain, with
// their hashes (so the archive is verifiable on its own), and purges them
// from the chain, which keeps the link to them (chain.Purge).
func (s *Store) runAudit(ctx context.Context, p *Policy, cutoff time.Time, holds []Hold, m *Manifest, res *RunResult) error {
	ivs := PurgeIntervals(ClassAudit, 0, cutoff, holds)
	head, err := chain.ReadHead(ctx, s.DB, p.OrgID)
	if err != nil {
		return err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT chain_seq, (created_at AT TIME ZONE current_setting('TimeZone')) FROM audit_logs
		WHERE COALESCE(org_id, 0) = $1 AND chain_seq > $2 AND chain_seq < $3 ORDER BY chain_seq LIMIT 200000`,
		p.OrgID, head.PurgedThroughSeq, head.Seq)
	if err != nil {
		return err
	}
	var times []time.Time
	for rows.Next() {
		var seq int64
		var t time.Time
		if err = rows.Scan(&seq, &t); err != nil {
			_ = rows.Close()
			return err
		}
		times = append(times, t)
	}
	cerr := rows.Err()
	_ = rows.Close()
	if cerr != nil {
		return cerr
	}
	first := head.PurgedThroughSeq + 1
	through := AuditPrefix(first, times, ivs)
	if through < first {
		res.Note = "no record older than the policy outside the holds"
		return nil
	}
	recs, err := s.DB.QueryContext(ctx, `SELECT row_to_json(l)::text FROM audit_logs l
		WHERE COALESCE(org_id, 0) = $1 AND chain_seq >= $2 AND chain_seq <= $3 ORDER BY chain_seq`, p.OrgID, first, through)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	var n int64
	for recs.Next() {
		var line string
		if err = recs.Scan(&line); err != nil {
			_ = recs.Close()
			return err
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
		n++
	}
	cerr = recs.Err()
	_ = recs.Close()
	if cerr != nil {
		return cerr
	}
	m.Extra = map[string]interface{}{"first_seq": first, "through_seq": through,
		"prev_hash_of_first": map[bool]string{true: chain.GenesisHash, false: head.PurgedThroughHash}[head.PurgedThroughSeq == 0]}
	data, sha, sig, err := BuildArchive(m, []archiveFile{{name: "audit_logs.jsonl", data: buf.Bytes(), rows: n}})
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if res.ArchiveID, err = s.saveArchive(ctx, tx, m, data, sha, sig, p.ID, cutoff, n); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// The records are immutable: the archive holds exactly what goes.
	res.Deleted, err = chain.Purge(ctx, s.DB, p.OrgID, through, res.ArchiveID, sha)
	if err != nil {
		return err
	}
	res.Archived = n
	return nil
}
