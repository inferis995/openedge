package qms

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Defect is a code of the organization's defect catalog.
type Defect struct {
	ID       int    `json:"id"`
	Code     string `json:"code"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Severity string `json:"severity"`
	Active   bool   `json:"active"`
}

// ListDefects lists the catalog (the inactive codes too with all).
func (s *Store) ListDefects(ctx context.Context, org int, all bool) ([]Defect, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, code, name, category, severity, active FROM quality_defect_codes
		WHERE org_id = $1 AND ($2 OR active) ORDER BY code`, org, all)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Defect{}
	for rows.Next() {
		var d Defect
		if err := rows.Scan(&d.ID, &d.Code, &d.Name, &d.Category, &d.Severity, &d.Active); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func validCategory(c string) bool {
	for _, x := range IshikawaCategories {
		if x == c {
			return true
		}
	}
	return false
}

// SaveDefect creates (id 0) or changes a code of the catalog.
func (s *Store) SaveDefect(ctx context.Context, org, id int, d *Defect) (*Defect, error) {
	d.Code, d.Name = strings.TrimSpace(d.Code), strings.TrimSpace(d.Name)
	if d.Code == "" || len(d.Code) > 40 || d.Name == "" || len(d.Name) > 120 {
		return nil, invalid("code: 1 to 40 characters, name 1 to 120")
	}
	if d.Category == "" {
		d.Category = "method"
	}
	if !validCategory(d.Category) {
		return nil, invalid("category: %s", strings.Join(IshikawaCategories, ", "))
	}
	if d.Severity == "" {
		d.Severity = "major"
	}
	if !validSeverity(d.Severity) {
		return nil, invalid("severity: minor, major or critical")
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO quality_defect_codes (org_id, code, name, category, severity, active)
			VALUES ($1,$2,$3,$4,$5,true) RETURNING id`, org, d.Code, d.Name, d.Category, d.Severity).Scan(&id)
		d.Active = true
	} else {
		var res sql.Result
		res, err = s.DB.ExecContext(ctx, `UPDATE quality_defect_codes SET code=$3, name=$4, category=$5, severity=$6, active=$7
			WHERE id = $1 AND org_id = $2`, id, org, d.Code, d.Name, d.Category, d.Severity, d.Active)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, invalid("a defect with code %q exists already", d.Code)
		}
		return nil, err
	}
	d.ID = id
	return d, nil
}

// DeleteDefect deletes a code no NC and no scrap uses; a code in use is deactivated.
func (s *Store) DeleteDefect(ctx context.Context, org, id int) (bool, error) {
	var used bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM quality_nc_defects d JOIN quality_defect_codes c ON c.id = d.defect_id
		WHERE c.id = $1 AND c.org_id = $2) OR EXISTS (SELECT 1 FROM order_events e WHERE e.defect_id = $1 AND e.org_id = $2)`, id, org).Scan(&used); err != nil {
		return false, err
	}
	var res sql.Result
	var err error
	if used {
		res, err = s.DB.ExecContext(ctx, `UPDATE quality_defect_codes SET active = false WHERE id = $1 AND org_id = $2`, id, org)
	} else {
		res, err = s.DB.ExecContext(ctx, `DELETE FROM quality_defect_codes WHERE id = $1 AND org_id = $2`, id, org)
	}
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	return used, nil
}

// SeedDefects loads an example catalog (only the codes not there yet).
func (s *Store) SeedDefects(ctx context.Context, org int) (int, error) {
	seed := []Defect{
		{Code: "DIM", Name: "Quota fuori tolleranza", Category: "machine", Severity: "major"},
		{Code: "SUP", Name: "Difetto superficiale (graffi, ammaccature)", Category: "method", Severity: "minor"},
		{Code: "BAV", Name: "Bava / sbavatura incompleta", Category: "machine", Severity: "minor"},
		{Code: "MAT", Name: "Materiale non conforme", Category: "material", Severity: "major"},
		{Code: "MON", Name: "Errore di montaggio", Category: "man", Severity: "major"},
		{Code: "ETI", Name: "Etichetta o marcatura errata", Category: "method", Severity: "minor"},
		{Code: "MIS", Name: "Errore di misura / strumento non tarato", Category: "measurement", Severity: "major"},
		{Code: "CON", Name: "Contaminazione", Category: "environment", Severity: "critical"},
		{Code: "FUN", Name: "Prova funzionale fallita", Category: "method", Severity: "critical"},
	}
	n := 0
	for _, d := range seed {
		res, err := s.DB.ExecContext(ctx, `INSERT INTO quality_defect_codes (org_id, code, name, category, severity) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (org_id, code) DO NOTHING`, org, d.Code, d.Name, d.Category, d.Severity)
		if err != nil {
			return n, err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			n++
		}
	}
	return n, nil
}

// Attachment is a photo or a document of an NC, a CAPA or an action.
type Attachment struct {
	ID          int64     `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	UploadedBy  string    `json:"uploaded_by"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

// allowedTypes are what may be attached: pictures and the usual documents,
// read from the bytes.
var allowedTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true,
	"application/pdf": true, "text/plain; charset=utf-8": true}

// AttachmentType is the content type of an attachment, read from its bytes;
// "" for a type that is not accepted (HEIC from a phone is accepted by its
// header).
func AttachmentType(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "heic" || string(data[8:12]) == "heix" || string(data[8:12]) == "mif1") {
		return "image/heic"
	}
	t := http.DetectContentType(data)
	if allowedTypes[t] {
		return t
	}
	return ""
}

func (s *Store) recordExists(ctx context.Context, org int, entity string, id int64) error {
	q := map[string]string{"nc": `SELECT EXISTS (SELECT 1 FROM quality_nc WHERE id = $1 AND org_id = $2)`,
		"capa":   `SELECT EXISTS (SELECT 1 FROM quality_capa WHERE id = $1 AND org_id = $2)`,
		"action": `SELECT EXISTS (SELECT 1 FROM quality_capa_actions WHERE id = $1 AND org_id = $2)`}[entity]
	if q == "" {
		return invalid("entity: nc, capa or action")
	}
	var ok bool
	if err := s.DB.QueryRowContext(ctx, q, id, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// ErrTooLarge is an attachment over the organization's limit.
var ErrTooLarge = errors.New("attachment too large")

// AddAttachment stores an attachment (at most 20 per record).
func (s *Store) AddAttachment(ctx context.Context, org int, entity string, id int64, name string, data []byte, by string) (*Attachment, error) {
	if err := s.recordExists(ctx, org, entity, id); err != nil {
		return nil, err
	}
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, invalid("the file is empty")
	}
	if len(data) > st.AttachmentMaxKB*1024 {
		return nil, ErrTooLarge
	}
	ct := AttachmentType(data)
	if ct == "" {
		return nil, invalid("attach a photo (JPEG, PNG, WebP, HEIC), a PDF or a text file")
	}
	var n int
	if err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM quality_attachments WHERE org_id = $1 AND entity = $2 AND record_id = $3`,
		org, entity, id).Scan(&n); err != nil {
		return nil, err
	}
	if n >= 20 {
		return nil, invalid("at most 20 attachments per record")
	}
	name = strings.TrimSpace(name)
	if len(name) > 200 {
		name = name[:200]
	}
	a := &Attachment{Filename: name, ContentType: ct, Size: len(data), UploadedBy: by}
	err = s.DB.QueryRowContext(ctx, `INSERT INTO quality_attachments (org_id, entity, record_id, filename, content_type, size, data, uploaded_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id, uploaded_at`, org, entity, id, name, ct, len(data), data, by).Scan(&a.ID, &a.UploadedAt)
	if err != nil {
		return nil, err
	}
	if entity == "nc" {
		_ = ncEvent(ctx, s.DB, org, id, by, "attachment", "", "", name, map[string]interface{}{"attachment_id": a.ID, "size": a.Size})
	}
	return a, nil
}

// ListAttachments lists a record's attachments (without their bytes).
func (s *Store) ListAttachments(ctx context.Context, org int, entity string, id int64) ([]Attachment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, filename, content_type, size, uploaded_by, uploaded_at FROM quality_attachments
		WHERE org_id = $1 AND entity = $2 AND record_id = $3 ORDER BY id`, org, entity, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.Filename, &a.ContentType, &a.Size, &a.UploadedBy, &a.UploadedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAttachment reads an attachment's bytes.
func (s *Store) GetAttachment(ctx context.Context, org int, entity string, id, att int64) (*Attachment, []byte, error) {
	a := &Attachment{ID: att}
	var data []byte
	err := s.DB.QueryRowContext(ctx, `SELECT filename, content_type, size, uploaded_by, uploaded_at, data FROM quality_attachments
		WHERE id = $1 AND org_id = $2 AND entity = $3 AND record_id = $4`, att, org, entity, id).
		Scan(&a.Filename, &a.ContentType, &a.Size, &a.UploadedBy, &a.UploadedAt, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	return a, data, err
}

// DeleteAttachment removes an attachment.
func (s *Store) DeleteAttachment(ctx context.Context, org int, entity string, id, att int64, by string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM quality_attachments WHERE id = $1 AND org_id = $2 AND entity = $3 AND record_id = $4`,
		att, org, entity, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if entity == "nc" {
		_ = ncEvent(ctx, s.DB, org, id, by, "attachment_removed", "", "", "", map[string]interface{}{"attachment_id": att})
	}
	return nil
}
