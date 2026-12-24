package nis2reg

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

// States of a document's version.
const (
	VersionDraft      = "draft"
	VersionApproved   = "approved"
	VersionSuperseded = "superseded"
)

// DocOther is the type of a document outside ACN's list; its name is the
// type_label.
const DocOther = "other"

// RecordType is the electronic signature's record type of a document
// version (its id).
const RecordType = "nis2_document"

// Document is a document the management bodies approve, with its versions.
type Document struct {
	ID           int64    `json:"id"`
	Type         string   `json:"doc_type"`
	TypeLabel    string   `json:"type_label"`
	Title        string   `json:"title"`
	OwnerID      *int     `json:"owner_id"`
	OwnerName    string   `json:"owner_name"`
	MeasureCodes []string `json:"measure_codes"`
	NextReviewOn string   `json:"next_review_on"`
	Note         string   `json:"note"`
	// Retired: no longer in use; it stays with its history, out of the
	// reviews.
	Retired   bool      `json:"retired"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	Versions  []Version `json:"versions"`

	// State is that of the version in force, or of the draft when none was
	// approved; "" without versions.
	State         string `json:"state"`
	ReviewOverdue bool   `json:"review_overdue"`
}

// Version is a version of a document.
type Version struct {
	ID         int64     `json:"id"`
	DocumentID int64     `json:"document_id"`
	Version    string    `json:"version"`
	State      string    `json:"state"`
	Title      string    `json:"title,omitempty"` // as approved
	Location   string    `json:"location"`        // where the original is, when it is not here
	ChangeNote string    `json:"change_note"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	File       *File     `json:"file"`
	// The approval: by whom, in which role, when; who recorded it.
	ApproverName  string     `json:"approver_name,omitempty"`
	ApproverRole  string     `json:"approver_role,omitempty"`
	ApprovedOn    string     `json:"approved_on,omitempty"`
	ApprovalNote  string     `json:"approval_note,omitempty"`
	ApprovalKind  string     `json:"approval_kind,omitempty"` // approval | signature
	SignatureID   *int64     `json:"signature_id,omitempty"`
	SignatureName string     `json:"signature_name,omitempty"`
	Meaning       string     `json:"signature_meaning,omitempty"`
	RecordedBy    string     `json:"recorded_by,omitempty"`
	RecordedAt    *time.Time `json:"recorded_at,omitempty"`

	authorID *int
}

// Approved is the version in force, or nil.
func (d *Document) Approved() *Version {
	for i := range d.Versions {
		if d.Versions[i].State == VersionApproved {
			return &d.Versions[i]
		}
	}
	return nil
}

// TypeName is the document's type in a language.
func (d *Document) TypeName(lang string) string {
	if t := MustCatalog().docType(d.Type); t != nil {
		return t.Title.In(lang)
	}
	return d.TypeLabel
}

const versionCols = `v.id, v.document_id, v.version, v.state, v.title, v.location, v.change_note, v.created_by_id, v.created_by, v.created_at,
	v.approver_name, v.approver_role, `

func (s *Store) versions(ctx context.Context, org int, doc int64) (map[int64][]Version, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT `+versionCols+day("v.approved_on")+`, v.approval_note, v.approval_kind, v.signature_id, v.signature_name,
		v.signature_meaning, v.recorded_by, v.recorded_at FROM nis2_document_versions v
		WHERE v.org_id = $1 AND ($2 = 0 OR v.document_id = $2) ORDER BY v.id DESC`, org, doc)
	if err != nil {
		return nil, err
	}
	out := map[int64][]Version{}
	for rows.Next() {
		var v Version
		if err = rows.Scan(&v.ID, &v.DocumentID, &v.Version, &v.State, &v.Title, &v.Location, &v.ChangeNote, &v.authorID, &v.CreatedBy, &v.CreatedAt,
			&v.ApproverName, &v.ApproverRole, &v.ApprovedOn, &v.ApprovalNote, &v.ApprovalKind, &v.SignatureID, &v.SignatureName,
			&v.Meaning, &v.RecordedBy, &v.RecordedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out[v.DocumentID] = append(out[v.DocumentID], v)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	files, err := s.filesOf(ctx, org, ownerVersion)
	if err != nil {
		return nil, err
	}
	for _, list := range out {
		for i := range list {
			if f := files[list[i].ID]; len(f) > 0 {
				list[i].File = &f[0]
			}
		}
	}
	return out, nil
}

// Documents lists the documents with their versions, newest version first.
func (s *Store) Documents(ctx context.Context, org int, a *Actor) ([]Document, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	return s.documents(ctx, org, 0)
}

// Document is one document.
func (s *Store) Document(ctx context.Context, org int, id int64, a *Actor) (*Document, error) {
	if err := readable(a); err != nil {
		return nil, err
	}
	list, err := s.documents(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nis2.ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) documents(ctx context.Context, org int, id int64) ([]Document, error) {
	//nolint:gosec // G202: fixed column names, no text from outside
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, d.doc_type, d.type_label, d.title, d.owner_user_id, COALESCE(NULLIF(u.full_name, ''), u.username, ''),
		d.measure_codes, `+day("d.next_review_on")+`, d.note, d.retired, d.created_by, d.created_at, d.updated_by, d.updated_at
		FROM nis2_documents d LEFT JOIN users u ON u.id = d.owner_user_id WHERE d.org_id = $1 AND ($2 = 0 OR d.id = $2) ORDER BY d.title, d.id`, org, id)
	if err != nil {
		return nil, err
	}
	out := []Document{}
	for rows.Next() {
		var d Document
		var codes pq.StringArray
		if err = rows.Scan(&d.ID, &d.Type, &d.TypeLabel, &d.Title, &d.OwnerID, &d.OwnerName, &codes, &d.NextReviewOn, &d.Note, &d.Retired,
			&d.CreatedBy, &d.CreatedAt, &d.UpdatedBy, &d.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		d.MeasureCodes = append([]string{}, codes...)
		out = append(out, d)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	vs, err := s.versions(ctx, org, id)
	if err != nil {
		return nil, err
	}
	today := s.Today(ctx, org)
	for i := range out {
		d := &out[i]
		d.Versions = append([]Version{}, vs[d.ID]...)
		if v := d.Approved(); v != nil {
			d.State = VersionApproved
		} else if len(d.Versions) > 0 {
			d.State = d.Versions[0].State
		}
		d.ReviewOverdue = !d.Retired && d.NextReviewOn != "" && d.NextReviewOn < today
	}
	return out, nil
}

// DocumentInput writes a document's record (not its versions).
type DocumentInput struct {
	Type         string   `json:"doc_type"`
	TypeLabel    string   `json:"type_label"`
	Title        string   `json:"title"`
	OwnerID      *int     `json:"owner_id"`
	MeasureCodes []string `json:"measure_codes"`
	NextReviewOn string   `json:"next_review_on"`
	Note         string   `json:"note"`
	Retired      bool     `json:"retired"`
}

// Input is the record as an input: what a partial change starts from.
func (d *Document) Input() *DocumentInput {
	return &DocumentInput{Type: d.Type, TypeLabel: d.TypeLabel, Title: d.Title, OwnerID: d.OwnerID, MeasureCodes: append([]string{}, d.MeasureCodes...),
		NextReviewOn: d.NextReviewOn, Note: d.Note, Retired: d.Retired}
}

func (s *Store) checkDocument(ctx context.Context, org int, in *DocumentInput) error {
	for _, f := range []struct {
		p    *string
		max  int
		name string
	}{{&in.Title, 200, "title"}, {&in.TypeLabel, 200, "type_label"}, {&in.Note, 4000, "note"}} {
		if err := text(f.p, f.max, f.name); err != nil {
			return err
		}
	}
	t := MustCatalog().docType(in.Type)
	switch {
	case t != nil:
		in.TypeLabel = ""
		if in.Title == "" {
			in.Title = t.Title.It
		}
		if in.MeasureCodes == nil {
			in.MeasureCodes = t.Codes
		}
	case in.Type == DocOther && in.TypeLabel != "":
	default:
		return invalid("doc_type: one of the document types, or %q with a type_label", DocOther)
	}
	if in.Title == "" {
		return invalid("title: required")
	}
	if err := optDay(&in.NextReviewOn, "next_review_on"); err != nil {
		return err
	}
	var err error
	if in.MeasureCodes, err = cleanCodes(in.MeasureCodes); err != nil {
		return err
	}
	return s.checkOwner(ctx, org, in.OwnerID)
}

// SaveDocument adds (id 0) or changes a document's record (managers).
func (s *Store) SaveDocument(ctx context.Context, org int, id int64, in *DocumentInput, a *Actor) (*Document, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	if err := s.checkDocument(ctx, org, in); err != nil {
		return nil, err
	}
	var err error
	if id == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO nis2_documents (org_id, doc_type, type_label, title, owner_user_id, measure_codes, next_review_on, note, retired, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10) RETURNING id`, org, in.Type, in.TypeLabel, in.Title, ownerArg(in.OwnerID),
			pq.StringArray(in.MeasureCodes), null(in.NextReviewOn), in.Note, in.Retired, a.Username).Scan(&id)
	} else {
		err = found(s.DB.ExecContext(ctx, `UPDATE nis2_documents SET doc_type = $3, type_label = $4, title = $5, owner_user_id = $6, measure_codes = $7,
			next_review_on = $8, note = $9, retired = $10, updated_by = $11, updated_at = NOW() WHERE org_id = $1 AND id = $2`, org, id, in.Type, in.TypeLabel,
			in.Title, ownerArg(in.OwnerID), pq.StringArray(in.MeasureCodes), null(in.NextReviewOn), in.Note, in.Retired, a.Username))
	}
	if err != nil {
		return nil, err
	}
	return s.Document(ctx, org, id, a)
}

// DeleteDocument removes a document of which no version was ever approved
// (managers); the others are retired.
func (s *Store) DeleteDocument(ctx context.Context, org int, id int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	d, err := s.Document(ctx, org, id, a)
	if err != nil {
		return err
	}
	for i := range d.Versions {
		if d.Versions[i].State != VersionDraft {
			return state("a version of this document was approved: retire the document, its history stays")
		}
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_documents WHERE org_id = $1 AND id = $2`, org, id))
}

// VersionInput writes a draft version.
type VersionInput struct {
	Version    string `json:"version"`
	Location   string `json:"location"`
	ChangeNote string `json:"change_note"`
}

// Input is the version as an input: what a partial change starts from.
func (v *Version) Input() *VersionInput {
	return &VersionInput{Version: v.Version, Location: v.Location, ChangeNote: v.ChangeNote}
}

func (in *VersionInput) check() error {
	if err := text(&in.Version, 40, "version"); err != nil {
		return err
	}
	if in.Version == "" {
		return invalid("version: required")
	}
	if err := text(&in.Location, 500, "location"); err != nil {
		return err
	}
	return text(&in.ChangeNote, 2000, "change_note")
}

func uniqueViolation(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

// SaveVersion adds a draft (vid 0) or changes the draft (managers). An
// approved version does not change: the next change is a new one.
func (s *Store) SaveVersion(ctx context.Context, org int, doc, vid int64, in *VersionInput, a *Actor) (*Document, int64, error) {
	if err := writable(a); err != nil {
		return nil, 0, err
	}
	if err := in.check(); err != nil {
		return nil, 0, err
	}
	d, err := s.Document(ctx, org, doc, a)
	if err != nil {
		return nil, 0, err
	}
	if vid == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO nis2_document_versions (org_id, document_id, version, location, change_note, created_by_id, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, org, doc, in.Version, in.Location, in.ChangeNote, ownerArg(&a.UserID), a.Username).Scan(&vid)
	} else {
		if err = draftOf(d, vid); err != nil {
			return nil, 0, err
		}
		err = found(s.DB.ExecContext(ctx, `UPDATE nis2_document_versions SET version = $4, location = $5, change_note = $6
			WHERE org_id = $1 AND document_id = $2 AND id = $3 AND state = 'draft'`, org, doc, vid, in.Version, in.Location, in.ChangeNote))
	}
	if uniqueViolation(err) {
		return nil, 0, state("this document already has a draft, or a version with this number")
	}
	if err != nil {
		return nil, 0, err
	}
	d, err = s.Document(ctx, org, doc, a)
	return d, vid, err
}

// draftOf checks that a version is the document's and still a draft.
func draftOf(d *Document, vid int64) error {
	for i := range d.Versions {
		if d.Versions[i].ID == vid {
			if d.Versions[i].State != VersionDraft {
				return state("version %s was approved and no longer changes: make a new version", d.Versions[i].Version)
			}
			return nil
		}
	}
	return nis2.ErrNotFound
}

// DeleteVersion removes a draft (managers).
func (s *Store) DeleteVersion(ctx context.Context, org int, doc, vid int64, a *Actor) error {
	if err := writable(a); err != nil {
		return err
	}
	d, err := s.Document(ctx, org, doc, a)
	if err != nil {
		return err
	}
	if err := draftOf(d, vid); err != nil {
		return err
	}
	return found(s.DB.ExecContext(ctx, `DELETE FROM nis2_document_versions WHERE org_id = $1 AND document_id = $2 AND id = $3 AND state = 'draft'`, org, doc, vid))
}

// SetVersionFile puts the document's file on a draft, in place of the one
// there (managers).
func (s *Store) SetVersionFile(ctx context.Context, org int, doc, vid int64, filename string, data []byte, a *Actor) (*File, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	d, err := s.Document(ctx, org, doc, a)
	if err != nil {
		return nil, err
	}
	if err = draftOf(d, vid); err != nil {
		return nil, err
	}
	var f *File
	err = s.tx(ctx, func(tx *sql.Tx) error {
		// The row is locked: an approval at the same moment waits, and then
		// sees the new file, or came first and this is refused.
		if err = lockDraft(ctx, tx, org, vid); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM nis2_register_files WHERE org_id = $1 AND version_id = $2`, org, vid); err != nil {
			return err
		}
		f, err = addFile(ctx, tx, org, ownerVersion, vid, filename, data, a)
		return err
	})
	return f, err
}

func lockDraft(ctx context.Context, tx *sql.Tx, org int, vid int64) error {
	var st string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM nis2_document_versions WHERE org_id = $1 AND id = $2 FOR UPDATE`, org, vid).Scan(&st); err != nil {
		return notFound(err)
	}
	if st != VersionDraft {
		return state("this version was approved and no longer changes: make a new version")
	}
	return nil
}

// VersionFile reads a version's file.
func (s *Store) VersionFile(ctx context.Context, org int, doc, vid int64, a *Actor) (*File, []byte, error) {
	d, err := s.Document(ctx, org, doc, a)
	if err != nil {
		return nil, nil, err
	}
	for i := range d.Versions {
		if d.Versions[i].ID == vid && d.Versions[i].File != nil {
			return s.readFile(ctx, org, ownerVersion, vid, d.Versions[i].File.ID)
		}
	}
	return nil, nil, nis2.ErrNotFound
}

// Approval is an approval as a person records it.
type Approval struct {
	ApproverName string `json:"approver_name"`
	ApproverRole string `json:"approver_role"`
	ApprovedOn   string `json:"approved_on"`
	Note         string `json:"note"`
	// NextReviewOn: nil proposes the type's interval; "" sets none.
	NextReviewOn *string `json:"next_review_on"`

	// Filled by the handler from the signature, when there is one.
	SignatureID   *int64 `json:"-"`
	SignatureName string `json:"-"`
	Meaning       string `json:"-"`
	// SignedHash is the content that was signed: the approval is refused if
	// the draft changed meanwhile.
	SignedHash string `json:"-"`
}

// CheckApproval says whether the version can be approved with this input: a
// draft, with its file or the place of the original. Asked before the
// signature, so nobody signs what would then be refused.
func (s *Store) CheckApproval(ctx context.Context, org int, doc, vid int64, in *Approval, a *Actor) (*Version, error) {
	if err := writable(a); err != nil {
		return nil, err
	}
	d, err := s.Document(ctx, org, doc, a)
	if err != nil {
		return nil, err
	}
	if err := draftOf(d, vid); err != nil {
		return nil, err
	}
	for _, f := range []struct {
		p    *string
		max  int
		name string
	}{{&in.ApproverName, 200, "approver_name"}, {&in.ApproverRole, 200, "approver_role"}, {&in.Note, 2000, "note"}} {
		if err := text(f.p, f.max, f.name); err != nil {
			return nil, err
		}
	}
	if in.ApproverName == "" || in.ApproverRole == "" {
		return nil, invalid("approver_name and approver_role: who approved and in which role (for example the board of directors)")
	}
	if err := optDay(&in.ApprovedOn, "approved_on"); err != nil {
		return nil, err
	}
	today := s.Today(ctx, org)
	if in.ApprovedOn == "" {
		in.ApprovedOn = today
	}
	if in.ApprovedOn > today {
		return nil, invalid("approved_on: not in the future")
	}
	if in.NextReviewOn != nil {
		if err := optDay(in.NextReviewOn, "next_review_on"); err != nil {
			return nil, err
		}
	} else {
		next := ""
		if t := MustCatalog().docType(d.Type); t != nil && t.ReviewMonths > 0 {
			next = addMonths(in.ApprovedOn, t.ReviewMonths)
		}
		in.NextReviewOn = &next
	}
	for i := range d.Versions {
		if v := &d.Versions[i]; v.ID == vid {
			if v.File == nil && v.Location == "" {
				return nil, state("attach the document, or say where the original is kept, before recording the approval")
			}
			return v, nil
		}
	}
	return nil, nis2.ErrNotFound
}

// AuthorID is who wrote the version, for the two-person rule of the
// signatures (0: unknown).
func (v *Version) AuthorID() int {
	if v.authorID == nil {
		return 0
	}
	return *v.authorID
}

// Approve records the approval of a draft: the version in force before is
// superseded, the next review is set (managers; the handler lets only a
// person in, and asks for the signature when that module is on).
func (s *Store) Approve(ctx context.Context, org int, doc, vid int64, in *Approval, a *Actor) (*Document, error) {
	if _, err := s.CheckApproval(ctx, org, doc, vid, in, a); err != nil {
		return nil, err
	}
	kind := "approval"
	if in.SignatureID != nil {
		kind = "signature"
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := lockDraft(ctx, tx, org, vid); err != nil {
			return err
		}
		if in.SignedHash != "" {
			c, _, err := versionContent(ctx, tx, org, vid)
			if err != nil {
				return err
			}
			if esign.RecordHash(c) != in.SignedHash {
				return state("the draft changed while it was being signed: check it and approve again")
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE nis2_document_versions SET state = 'superseded' WHERE org_id = $1 AND document_id = $2 AND state = 'approved'`, org, doc); err != nil {
			return err
		}
		if err := found(tx.ExecContext(ctx, `UPDATE nis2_document_versions v SET state = 'approved', title = d.title, approver_name = $4, approver_role = $5,
			approved_on = $6, approval_note = $7, approval_kind = $8, signature_id = $9, signature_name = $10, signature_meaning = $11, recorded_by = $12,
			recorded_at = $13 FROM nis2_documents d WHERE d.id = v.document_id AND v.org_id = $1 AND v.document_id = $2 AND v.id = $3`,
			org, doc, vid, in.ApproverName, in.ApproverRole, in.ApprovedOn, in.Note, kind, in.SignatureID, in.SignatureName, in.Meaning, a.Username, s.now())); err != nil {
			return err
		}
		return found(tx.ExecContext(ctx, `UPDATE nis2_documents SET next_review_on = $3, updated_by = $4, updated_at = NOW() WHERE org_id = $1 AND id = $2`,
			org, doc, null(*in.NextReviewOn), a.Username))
	})
	if err != nil {
		return nil, err
	}
	return s.Document(ctx, org, doc, a)
}

// signedVersion is what an approval signs: the document, the version, the
// file's fingerprint or where the original is. Only what no longer changes
// after the approval, or an old signature would look altered.
type signedVersion struct {
	DocumentID int64  `json:"document_id"`
	VersionID  int64  `json:"version_id"`
	Title      string `json:"title"`
	Version    string `json:"version"`
	Filename   string `json:"filename,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Location   string `json:"location,omitempty"`
	ChangeNote string `json:"change_note,omitempty"`
}

func versionContent(ctx context.Context, q querier, org int, vid int64) (*signedVersion, int, error) {
	c := &signedVersion{VersionID: vid}
	var author int
	err := q.QueryRowContext(ctx, `SELECT v.document_id, COALESCE(NULLIF(v.title, ''), d.title), v.version, v.location, v.change_note,
		COALESCE(f.filename, ''), COALESCE(f.sha256, ''), COALESCE(v.created_by_id, 0) FROM nis2_document_versions v
		JOIN nis2_documents d ON d.id = v.document_id LEFT JOIN nis2_register_files f ON f.version_id = v.id
		WHERE v.org_id = $1 AND v.id = $2`, org, vid).
		Scan(&c.DocumentID, &c.Title, &c.Version, &c.Location, &c.ChangeNote, &c.Filename, &c.SHA256, &author)
	return c, author, err
}

func init() {
	// The signature service reads the version again when a signature is
	// checked: what was approved must still give the same content.
	esign.RegisterRecord(RecordType, func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		vid, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
		if err != nil {
			return nil, 0, esign.ErrNotFound
		}
		c, author, err := versionContent(ctx, db, org, vid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, esign.ErrNotFound
		}
		return c, author, err
	})
}
