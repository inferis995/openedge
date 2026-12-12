package shiftlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// Store reads and writes the logbook.
type Store struct {
	DB *sql.DB
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Limits on what an entry carries.
const (
	MaxText      = 8000
	MaxLinks     = 20
	MaxOpenItems = 30
	MaxItemText  = 500
)

// NewEntry is what a writer gives.
type NewEntry struct {
	Kind      string   `json:"kind"`
	Category  string   `json:"category"`
	SiteID    *int     `json:"site_id,omitempty"`
	Text      string   `json:"text"`
	Links     []Link   `json:"links,omitempty"`
	OpenItems []string `json:"open_items,omitempty"`
	RefID     *int64   `json:"ref_id,omitempty"`
	// Set by the caller, never by the request body.
	Source     string    `json:"-"`
	Via        string    `json:"-"`
	AuthorID   *int      `json:"-"`
	Author     string    `json:"-"`
	OccurredAt time.Time `json:"-"`
}

func invalid(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// check validates an entry's own fields.
func (in *NewEntry) check() error {
	in.Text = strings.TrimSpace(in.Text)
	switch in.Kind {
	case KindNote, KindAuto, KindHandover, KindCorrection, KindAck:
	default:
		return invalid("kind %q", in.Kind)
	}
	if in.Kind == KindHandover {
		in.Category = "consegna"
	}
	if in.Kind == KindAck {
		in.Category = "consegna"
	}
	if in.Category == "" {
		in.Category = "nota"
	}
	if !validCategory(in.Category) {
		return invalid("category %q (one of %s)", in.Category, strings.Join(Categories, ", "))
	}
	if in.Text == "" && in.Kind != KindAck {
		return invalid("the text is empty")
	}
	if utf8.RuneCountInString(in.Text) > MaxText {
		return invalid("the text is longer than %d characters", MaxText)
	}
	if err := in.checkLinksAndItems(); err != nil {
		return err
	}
	if (in.Kind == KindCorrection || in.Kind == KindAck) != (in.RefID != nil) {
		return invalid("a correction or an acknowledgement names the entry it is about (ref_id), and only they do")
	}
	if strings.TrimSpace(in.Author) == "" {
		return invalid("no author")
	}
	return nil
}

// checkLinksAndItems validates the links' shape and trims the open items.
func (in *NewEntry) checkLinksAndItems() error {
	if len(in.Links) > MaxLinks {
		return invalid("at most %d links", MaxLinks)
	}
	for _, l := range in.Links {
		if !validLinkType(l.Type) || l.ID <= 0 {
			return invalid("link %s %d (types: %s)", l.Type, l.ID, strings.Join(LinkTypes, ", "))
		}
	}
	if in.Kind != KindHandover && len(in.OpenItems) > 0 {
		return invalid("open items belong to a handover")
	}
	items := in.OpenItems[:0:0]
	for _, it := range in.OpenItems {
		if it = strings.TrimSpace(it); it != "" {
			if utf8.RuneCountInString(it) > MaxItemText {
				return invalid("an open item is longer than %d characters", MaxItemText)
			}
			items = append(items, it)
		}
	}
	if len(items) > MaxOpenItems {
		return invalid("at most %d open items", MaxOpenItems)
	}
	in.OpenItems = items
	return nil
}

// linkTables says where each kind of link lives, scoped to the organization.
var linkTables = map[string]string{
	"tag": `SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2`,
	"alarm": `SELECT 1 FROM alarm_events e JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE e.id = $1 AND s.org_id = $2`,
	"equipment":  `SELECT 1 FROM assets WHERE id = $1 AND org_id = $2`,
	"work_order": `SELECT 1 FROM cmms_work_orders WHERE id = $1 AND org_id = $2`,
	"nc":         `SELECT 1 FROM quality_nc WHERE id = $1 AND org_id = $2`,
}

// checkLinks: every link names something of the organization.
func checkLinks(ctx context.Context, q querier, org int, links []Link) error {
	for _, l := range links {
		var one int
		err := q.QueryRowContext(ctx, linkTables[l.Type], l.ID, org).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("%s %d is not of this organization", l.Type, l.ID)
		}
		if err != nil {
			// A pack whose table is not there (the module never ran).
			return invalid("%s %d: %v", l.Type, l.ID, err)
		}
	}
	return nil
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// ShiftInfo is the shift running at a moment.
type ShiftInfo struct {
	ID    int       `json:"id"`
	Name  string    `json:"name"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// ShiftAt is the organization's shift running at a moment (nil: none),
// on the clock of the site (or of the organization).
func (s *Store) ShiftAt(ctx context.Context, org int, siteID *int, at time.Time) *ShiftInfo {
	list, err := shifts.Load(ctx, s.DB, shifts.Scope{OrgID: org})
	if err != nil || len(list) == 0 {
		return nil
	}
	site := 0
	if siteID != nil {
		site = *siteID
	}
	sh, start, end := shifts.ActiveAtIn(list, at, orgzone.Load(ctx, s.DB, org).Location(site, time.Local))
	if sh == nil {
		return nil
	}
	return &ShiftInfo{ID: sh.ID, Name: sh.Name, Start: start, End: end}
}

// Append writes an entry at the end of the organization's chain. An
// automatic entry whose source was written already is not written again:
// the one there is answered.
//
//nolint:gocyclo // each kind's own checks, the chain, the insert
func (s *Store) Append(ctx context.Context, org int, in *NewEntry) (*Entry, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// One writer per organization's chain at a time.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('shift_log_entries'), $1)`, org); err != nil {
		return nil, err
	}
	if in.Source != "" {
		var id int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM shift_log_entries WHERE org_id = $1 AND source = $2`, org, in.Source).Scan(&id)
		if err == nil {
			_ = tx.Rollback()
			return s.Get(ctx, org, id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if in.SiteID != nil {
		var one int
		if err = tx.QueryRowContext(ctx, `SELECT 1 FROM sites WHERE id = $1 AND org_id = $2`, *in.SiteID, org).Scan(&one); err != nil {
			return nil, invalid("site %d is not of this organization", *in.SiteID)
		}
	}
	if err = checkLinks(ctx, tx, org, in.Links); err != nil {
		return nil, err
	}
	if in.RefID != nil {
		var refKind string
		var refAuthor sql.NullInt64
		var refSite sql.NullInt64
		err = tx.QueryRowContext(ctx, `SELECT kind, author_id, site_id FROM shift_log_entries WHERE id = $1 AND org_id = $2`, *in.RefID, org).
			Scan(&refKind, &refAuthor, &refSite)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		switch in.Kind {
		case KindAck:
			if refKind != KindHandover {
				return nil, fmt.Errorf("%w: entry %d is not a handover", ErrConflict, *in.RefID)
			}
			if in.AuthorID != nil && refAuthor.Valid && int(refAuthor.Int64) == *in.AuthorID {
				return nil, ErrSelfAck
			}
			var acked int64
			if qerr := tx.QueryRowContext(ctx, `SELECT id FROM shift_log_entries WHERE ref_id = $1 AND kind = 'ack'`, *in.RefID).Scan(&acked); qerr == nil {
				return nil, fmt.Errorf("%w: the handover was acknowledged already (entry %d)", ErrConflict, acked)
			}
		case KindCorrection:
			if refKind == KindAck {
				return nil, fmt.Errorf("%w: an acknowledgement is not corrected", ErrConflict)
			}
		}
		if in.SiteID == nil && refSite.Valid {
			v := int(refSite.Int64)
			in.SiteID = &v
		}
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	occurred := in.OccurredAt
	if occurred.IsZero() {
		occurred = now
	}
	e := &Entry{Kind: in.Kind, Category: in.Category, SiteID: in.SiteID, Text: in.Text, Links: in.Links, OpenItems: in.OpenItems,
		RefID: in.RefID, Source: in.Source, Via: in.Via, AuthorID: in.AuthorID, Author: in.Author,
		OccurredAt: occurred.UTC().Truncate(time.Microsecond), At: now}
	if e.Links == nil {
		e.Links = []Link{}
	}
	if e.OpenItems == nil {
		e.OpenItems = []string{}
	}
	if sh := s.ShiftAt(ctx, org, in.SiteID, occurred); sh != nil {
		id, start := sh.ID, sh.Start.UTC().Truncate(time.Microsecond)
		e.ShiftID, e.ShiftName, e.ShiftStart = &id, sh.Name, &start
	}
	var prevSeq sql.NullInt64
	var prevHash sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT seq, hash FROM shift_log_entries WHERE org_id = $1 ORDER BY seq DESC LIMIT 1`, org).Scan(&prevSeq, &prevHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	e.Seq, e.PrevHash = 1, chain.GenesisHash
	if prevSeq.Valid {
		e.Seq, e.PrevHash = prevSeq.Int64+1, prevHash.String
	}
	e.Hash = Hash(e.PrevHash, org, e)
	links, _ := json.Marshal(e.Links)
	items, _ := json.Marshal(e.OpenItems)
	err = tx.QueryRowContext(ctx, `INSERT INTO shift_log_entries (org_id, seq, kind, category, site_id, shift_id, shift_name, shift_start,
			text, links, open_items, ref_id, source, via, author_id, author, occurred_at, at, prev_hash, hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20) RETURNING id`,
		org, e.Seq, e.Kind, e.Category, nullInt(e.SiteID), nullInt(e.ShiftID), e.ShiftName, nullTime(e.ShiftStart),
		e.Text, links, items, nullInt64(e.RefID), e.Source, e.Via, nullInt(e.AuthorID), e.Author, e.OccurredAt, e.At, e.PrevHash, e.Hash).Scan(&e.ID)
	if err != nil {
		var pe *pq.Error
		if errors.As(err, &pe) && pe.Code == "23505" {
			return nil, fmt.Errorf("%w: %s", ErrConflict, pe.Message)
		}
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return e, nil
}

func nullInt(p *int) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt64(p *int64) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

func nullTime(p *time.Time) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

const entryColumns = `e.id, e.seq, e.kind, e.category, e.site_id, e.shift_id, e.shift_name, e.shift_start, e.text, e.links, e.open_items,
	e.ref_id, e.source, e.via, e.author_id, e.author, e.occurred_at, e.at, e.prev_hash, e.hash, COALESCE(s.name, '')`

const entryFrom = ` FROM shift_log_entries e LEFT JOIN sites s ON s.id = e.site_id`

func scanEntry(sc interface{ Scan(...interface{}) error }) (*Entry, error) {
	var e Entry
	var site, shift, author sql.NullInt64
	var ref sql.NullInt64
	var start sql.NullTime
	var links, items []byte
	if err := sc.Scan(&e.ID, &e.Seq, &e.Kind, &e.Category, &site, &shift, &e.ShiftName, &start, &e.Text, &links, &items,
		&ref, &e.Source, &e.Via, &author, &e.Author, &e.OccurredAt, &e.At, &e.PrevHash, &e.Hash, &e.SiteName); err != nil {
		return nil, err
	}
	ip := func(n sql.NullInt64) *int {
		if !n.Valid {
			return nil
		}
		v := int(n.Int64)
		return &v
	}
	e.SiteID, e.ShiftID, e.AuthorID = ip(site), ip(shift), ip(author)
	if ref.Valid {
		v := ref.Int64
		e.RefID = &v
	}
	if start.Valid {
		t := start.Time
		e.ShiftStart = &t
	}
	e.Links, e.OpenItems = []Link{}, []string{}
	_ = json.Unmarshal(links, &e.Links)
	_ = json.Unmarshal(items, &e.OpenItems)
	return &e, nil
}

// Filter narrows a list of entries.
type Filter struct {
	From, To *time.Time // on occurred_at
	SiteID   int
	ShiftID  int
	Category string
	Kind     string
	Text     string // in the text and the open items
	// PendingOnly: handovers not acknowledged yet.
	PendingOnly bool
	Limit       int
	// Ascending: oldest first (the timeline, the exports).
	Ascending bool
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// List reads the organization's entries, newest first unless Ascending.
func (s *Store) List(ctx context.Context, org int, f *Filter) ([]Entry, error) {
	where := []string{"e.org_id = $1"}
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.From != nil {
		add("e.occurred_at >= ?", *f.From)
	}
	if f.To != nil {
		add("e.occurred_at < ?", *f.To)
	}
	if f.SiteID > 0 {
		add("e.site_id = ?", f.SiteID)
	}
	if f.ShiftID > 0 {
		add("e.shift_id = ?", f.ShiftID)
	}
	if f.Category != "" {
		add("e.category = ?", f.Category)
	}
	if f.Kind != "" {
		add("e.kind = ?", f.Kind)
	}
	if f.Text != "" {
		// The same parameter twice: add numbers every ? alike.
		add("(e.text ILIKE ? ESCAPE '\\' OR e.open_items::text ILIKE ? ESCAPE '\\')", "%"+escapeLike(f.Text)+"%")
	}
	if f.PendingOnly {
		where = append(where, "e.kind = 'handover' AND NOT EXISTS (SELECT 1 FROM shift_log_entries a WHERE a.ref_id = e.id AND a.kind = 'ack')")
	}
	limit := f.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	order := "DESC"
	if f.Ascending {
		order = "ASC"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+entryColumns+entryFrom+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY e.occurred_at `+order+`, e.seq `+order+` LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Entry{}
	for rows.Next() {
		e, serr := scanEntry(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, s.annotate(ctx, org, out)
}

// annotate adds each entry's corrections and each handover's acknowledgement.
func (s *Store) annotate(ctx context.Context, org int, list []Entry) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]int64, len(list))
	at := map[int64]int{}
	for i := range list {
		ids[i] = list[i].ID
		at[list[i].ID] = i
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, ref_id, kind, author, at, text FROM shift_log_entries
		WHERE org_id = $1 AND ref_id = ANY($2) ORDER BY seq`, org, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, ref int64
		var kind, author, text string
		var when time.Time
		if err := rows.Scan(&id, &ref, &kind, &author, &when, &text); err != nil {
			return err
		}
		e := &list[at[ref]]
		switch kind {
		case KindCorrection:
			e.CorrectedBy = append(e.CorrectedBy, id)
		case KindAck:
			e.Ack = &AckInfo{EntryID: id, By: author, At: when, Comment: text}
		}
	}
	return rows.Err()
}

// Get reads one entry with its corrections and acknowledgement.
func (s *Store) Get(ctx context.Context, org int, id int64) (*Entry, error) {
	e, err := scanEntry(s.DB.QueryRowContext(ctx, `SELECT `+entryColumns+entryFrom+` WHERE e.org_id = $1 AND e.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	one := []Entry{*e}
	if err := s.annotate(ctx, org, one); err != nil {
		return nil, err
	}
	return &one[0], nil
}

// Thread is an entry, the entries correcting it (and those correcting
// them), and a handover's acknowledgement: what the detail view shows.
func (s *Store) Thread(ctx context.Context, org int, id int64) ([]Entry, error) {
	rows, err := s.DB.QueryContext(ctx, `WITH RECURSIVE t AS (
			SELECT id FROM shift_log_entries WHERE org_id = $1 AND id = $2
			UNION SELECT c.id FROM shift_log_entries c JOIN t ON c.ref_id = t.id WHERE c.org_id = $1)
		SELECT `+entryColumns+entryFrom+` WHERE e.id IN (SELECT id FROM t) ORDER BY e.seq`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Entry{}
	for rows.Next() {
		e, serr := scanEntry(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, s.annotate(ctx, org, out)
}

// VerifyResult is a walk of an organization's logbook.
type VerifyResult struct {
	OK         bool         `json:"ok"`
	Checked    int64        `json:"checked"`
	HeadSeq    int64        `json:"head_seq"`
	HeadHash   string       `json:"head_hash"`
	Broken     *chain.Break `json:"broken,omitempty"`
	VerifiedAt time.Time    `json:"verified_at"`
}

// Verify recomputes every entry's hash and link, in sequence order.
func (s *Store) Verify(ctx context.Context, org int) (*VerifyResult, error) {
	res := &VerifyResult{VerifiedAt: s.now().UTC(), HeadHash: chain.GenesisHash}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+entryColumns+entryFrom+` WHERE e.org_id = $1 ORDER BY e.seq`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var list []Entry
	for rows.Next() {
		e, serr := scanEntry(rows)
		if serr != nil {
			return nil, serr
		}
		list = append(list, *e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	res.Checked, res.Broken = Verify(org, list)
	if n := len(list); n > 0 {
		res.HeadSeq, res.HeadHash = list[n-1].Seq, list[n-1].Hash
	}
	res.OK = res.Broken == nil
	return res, nil
}

// Settings say which automatic entries the logbook writes.
type Settings struct {
	AutoAlarmAck   bool `json:"auto_alarm_ack"`
	AutoCritical   bool `json:"auto_critical"`
	AutoInterlocks bool `json:"auto_interlocks"`
	AutoWrites     bool `json:"auto_writes"`
	AutoSequences  bool `json:"auto_sequences"`
	AutoSchedules  bool `json:"auto_schedules"`
}

// DefaultSettings: everything on.
func DefaultSettings() Settings {
	return Settings{true, true, true, true, true, true}
}

// Any says whether any automatic entry is on.
func (st *Settings) Any() bool {
	return st.AutoAlarmAck || st.AutoCritical || st.AutoInterlocks || st.AutoWrites || st.AutoSequences || st.AutoSchedules
}

// GetSettings reads the organization's settings (the defaults when never saved).
func (s *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	st := DefaultSettings()
	err := s.DB.QueryRowContext(ctx, `SELECT auto_alarm_ack, auto_critical, auto_interlocks, auto_writes, auto_sequences, auto_schedules
		FROM shift_log_settings WHERE org_id = $1`, org).
		Scan(&st.AutoAlarmAck, &st.AutoCritical, &st.AutoInterlocks, &st.AutoWrites, &st.AutoSequences, &st.AutoSchedules)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	return st, err
}

// SaveSettings stores the organization's settings.
func (s *Store) SaveSettings(ctx context.Context, org int, st *Settings) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO shift_log_settings (org_id, auto_alarm_ack, auto_critical, auto_interlocks, auto_writes,
			auto_sequences, auto_schedules, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,NOW())
		ON CONFLICT (org_id) DO UPDATE SET auto_alarm_ack = EXCLUDED.auto_alarm_ack, auto_critical = EXCLUDED.auto_critical,
			auto_interlocks = EXCLUDED.auto_interlocks, auto_writes = EXCLUDED.auto_writes, auto_sequences = EXCLUDED.auto_sequences,
			auto_schedules = EXCLUDED.auto_schedules, updated_at = NOW()`,
		org, st.AutoAlarmAck, st.AutoCritical, st.AutoInterlocks, st.AutoWrites, st.AutoSequences, st.AutoSchedules)
	return err
}
