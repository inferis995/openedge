package assessment

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"
)

// MaxEvidenceBytes is the largest evidence file.
const MaxEvidenceBytes = 25 << 20

// ErrTooLarge is a file over MaxEvidenceBytes.
var ErrTooLarge = errors.New("file too large")

// Evidence is a file attached to a question (or to the assessment): a
// photo of a cabinet, a policy, a firewall export.
type Evidence struct {
	ID          int64     `json:"id"`
	Framework   string    `json:"framework"`
	QuestionID  string    `json:"question_id"`
	ZoneID      int64     `json:"zone_id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	SHA256      string    `json:"sha256"`
	Note        string    `json:"note"`
	ClientID    string    `json:"client_id,omitempty"`
	UploadedBy  string    `json:"uploaded_by"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

// officeTypes are the documents accepted by their extension: their
// content sniffs as a zip.
var officeTypes = map[string]string{
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".zip":  "application/zip",
}

// EvidenceType decides the type a file is stored and served with, from
// its content: images (not SVG), PDF, plain text and CSV, Office documents,
// zip archives. Anything else (HTML, scripts, SVG, executables) is refused.
func EvidenceType(filename string, data []byte) (string, bool) {
	ct := http.DetectContentType(data)
	base := strings.TrimSpace(strings.SplitN(ct, ";", 2)[0])
	ext := strings.ToLower(path.Ext(filename))
	switch {
	case base == "image/png" || base == "image/jpeg" || base == "image/gif" || base == "image/webp" || base == "image/bmp":
		return base, true
	case base == "application/pdf":
		return base, true
	case base == "text/plain":
		if ext == ".csv" {
			return "text/csv; charset=utf-8", true
		}
		return "text/plain; charset=utf-8", true
	case base == "application/zip":
		if t, ok := officeTypes[ext]; ok {
			return t, true
		}
	}
	// HEIC photos from phones: DetectContentType does not know them.
	if (ext == ".heic" || ext == ".heif") && len(data) > 12 && string(data[4:8]) == "ftyp" {
		return "image/heic", true
	}
	return "", false
}

func cleanFilename(n string) string {
	n = path.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == '/' {
			return '_'
		}
		return r
	}, n)
	if n == "." || n == "/" || n == "" {
		n = "file"
	}
	if len(n) > 200 {
		n = n[len(n)-200:]
	}
	return n
}

// AddEvidence stores a file. A client id (the offline queue's) makes the
// upload idempotent: the same id answers with the file already stored.
func (s *Store) AddEvidence(ctx context.Context, org int, id int64, e *Evidence, data []byte, a *Actor) (*Evidence, error) {
	if !a.Writer {
		return nil, ErrForbidden
	}
	if len(data) == 0 {
		return nil, invalid("empty file")
	}
	if len(data) > MaxEvidenceBytes {
		return nil, ErrTooLarge
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return nil, err
	}
	if cur.Status == StatusFrozen {
		return nil, &StateError{Msg: "the assessment is frozen"}
	}
	if e.QuestionID != "" {
		if err := s.checkKey(ctx, org, id, cur, e.Framework, e.QuestionID, e.ZoneID); err != nil {
			return nil, err
		}
	} else {
		e.Framework, e.ZoneID = "", 0
	}
	ct, ok := EvidenceType(e.Filename, data)
	if !ok {
		return nil, invalid("file type not accepted: photos, PDF, text, CSV, Office documents or zip")
	}
	e.ContentType = ct
	e.Filename = cleanFilename(e.Filename)
	e.Size = len(data)
	sum := sha256.Sum256(data)
	e.SHA256 = hex.EncodeToString(sum[:])
	if len(e.Note) > 2000 {
		e.Note = e.Note[:2000]
	}
	e.ClientID = strings.TrimSpace(e.ClientID)
	if len(e.ClientID) > 100 {
		return nil, invalid("client_id too long")
	}
	var cid interface{}
	if e.ClientID != "" {
		cid = e.ClientID
		if existing, err := s.evidenceByClient(ctx, org, id, e.ClientID); err == nil {
			return existing, nil
		}
	}
	e.UploadedBy = a.Username
	err = s.DB.QueryRowContext(ctx, `INSERT INTO assessment_evidence (assessment_id, org_id, framework, question_id, zone_id, filename, content_type,
		size, sha256, data, note, client_id, uploaded_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id, uploaded_at`, id, org, e.Framework, e.QuestionID, e.ZoneID, e.Filename, e.ContentType, e.Size, e.SHA256, data, e.Note, cid,
		e.UploadedBy).Scan(&e.ID, &e.UploadedAt)
	if err != nil && strings.Contains(err.Error(), "duplicate key") && e.ClientID != "" {
		return s.evidenceByClient(ctx, org, id, e.ClientID)
	}
	if err != nil {
		return nil, err
	}
	s.changed(org, id, "evidence")
	return e, nil
}

const evidenceCols = `id, framework, question_id, zone_id, filename, content_type, size, sha256, note, COALESCE(client_id, ''), uploaded_by, uploaded_at`

func scanEvidence(r scanner) (*Evidence, error) {
	var e Evidence
	err := r.Scan(&e.ID, &e.Framework, &e.QuestionID, &e.ZoneID, &e.Filename, &e.ContentType, &e.Size, &e.SHA256, &e.Note, &e.ClientID,
		&e.UploadedBy, &e.UploadedAt)
	return &e, err
}

func (s *Store) evidenceByClient(ctx context.Context, org int, id int64, clientID string) (*Evidence, error) {
	e, err := scanEvidence(s.DB.QueryRowContext(ctx, `SELECT `+evidenceCols+` FROM assessment_evidence
		WHERE assessment_id = $1 AND org_id = $2 AND client_id = $3`, id, org, clientID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// ListEvidence lists the assessment's files (without their content).
func (s *Store) ListEvidence(ctx context.Context, org int, id int64) ([]Evidence, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+evidenceCols+` FROM assessment_evidence WHERE assessment_id = $1 AND org_id = $2
		ORDER BY framework, question_id, zone_id, id`, id, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Evidence{}
	for rows.Next() {
		e, err := scanEvidence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetEvidence returns a file with its content.
func (s *Store) GetEvidence(ctx context.Context, org int, id, eid int64) (*Evidence, []byte, error) {
	var data []byte
	var e Evidence
	err := s.DB.QueryRowContext(ctx, `SELECT `+evidenceCols+`, data FROM assessment_evidence WHERE id = $1 AND assessment_id = $2 AND org_id = $3`,
		eid, id, org).Scan(&e.ID, &e.Framework, &e.QuestionID, &e.ZoneID, &e.Filename, &e.ContentType, &e.Size, &e.SHA256, &e.Note, &e.ClientID,
		&e.UploadedBy, &e.UploadedAt, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return &e, data, nil
}

// DeleteEvidence removes a file of an assessment that is not frozen.
func (s *Store) DeleteEvidence(ctx context.Context, org int, id, eid int64, a *Actor) error {
	if !a.Writer {
		return ErrForbidden
	}
	cur, err := s.Get(ctx, org, id, a)
	if err != nil {
		return err
	}
	if cur.Status == StatusFrozen {
		return &StateError{Msg: "the assessment is frozen"}
	}
	res, err := s.DB.ExecContext(ctx, `DELETE FROM assessment_evidence WHERE id = $1 AND assessment_id = $2 AND org_id = $3`, eid, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.changed(org, id, "evidence")
	return nil
}
