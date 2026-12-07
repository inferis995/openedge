package esign

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode"
)

// Policy is an organization's account policy (§11.300, Annex 11 §12):
// password rules, sessions that end, a periodic review of who may do what,
// and whether shared accounts may sign.
type Policy struct {
	MinPasswordLength     int    `json:"min_password_length"`
	PasswordClasses       int    `json:"password_classes"`
	PasswordMaxAgeDays    int    `json:"password_max_age_days"`
	SessionIdleMinutes    int    `json:"session_idle_minutes"`
	ReauthIntervalMinutes int    `json:"reauth_interval_minutes"`
	AccessReviewDays      int    `json:"access_review_days"`
	ForbidSharedAccounts  bool   `json:"forbid_shared_accounts"`
	Stored                bool   `json:"stored"`
	UpdatedBy             string `json:"updated_by,omitempty"`
}

// DefaultPolicy is the policy before an organization sets its own.
func DefaultPolicy() Policy {
	return Policy{MinPasswordLength: 12, AccessReviewDays: 90, ForbidSharedAccounts: true}
}

// GetPolicy reads an organization's account policy.
func GetPolicy(ctx context.Context, db *sql.DB, org int) (Policy, error) {
	p := DefaultPolicy()
	err := db.QueryRowContext(ctx, `SELECT min_password_length, password_classes, password_max_age_days, session_idle_minutes,
		reauth_interval_minutes, access_review_days, forbid_shared_accounts, updated_by
		FROM compliance_account_policy WHERE org_id = $1`, org).
		Scan(&p.MinPasswordLength, &p.PasswordClasses, &p.PasswordMaxAgeDays, &p.SessionIdleMinutes,
			&p.ReauthIntervalMinutes, &p.AccessReviewDays, &p.ForbidSharedAccounts, &p.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p.Stored = true
	return p, nil
}

// Validate checks a policy's ranges.
func (p *Policy) Validate() error {
	switch {
	case p.MinPasswordLength < 12 || p.MinPasswordLength > 128:
		return fmt.Errorf("%w: min_password_length is 12 to 128 (the product never stores a shorter password)", ErrInvalid)
	case p.PasswordClasses < 0 || p.PasswordClasses > 4:
		return fmt.Errorf("%w: password_classes is 0 to 4", ErrInvalid)
	case p.PasswordMaxAgeDays < 0 || p.PasswordMaxAgeDays > 3650:
		return fmt.Errorf("%w: password_max_age_days is 0 (never) to 3650", ErrInvalid)
	case p.SessionIdleMinutes < 0 || p.SessionIdleMinutes > 1440:
		return fmt.Errorf("%w: session_idle_minutes is 0 (off) to 1440", ErrInvalid)
	case p.ReauthIntervalMinutes < 0 || p.ReauthIntervalMinutes > 10080:
		return fmt.Errorf("%w: reauth_interval_minutes is 0 (off) to 10080", ErrInvalid)
	case p.AccessReviewDays < 0 || p.AccessReviewDays > 3650:
		return fmt.Errorf("%w: access_review_days is 0 (off) to 3650", ErrInvalid)
	}
	return nil
}

// SavePolicy stores an organization's account policy.
func SavePolicy(ctx context.Context, db *sql.DB, org int, p *Policy, by string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO compliance_account_policy (org_id, min_password_length, password_classes,
			password_max_age_days, session_idle_minutes, reauth_interval_minutes, access_review_days, forbid_shared_accounts, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW())
		ON CONFLICT (org_id) DO UPDATE SET min_password_length = EXCLUDED.min_password_length, password_classes = EXCLUDED.password_classes,
			password_max_age_days = EXCLUDED.password_max_age_days, session_idle_minutes = EXCLUDED.session_idle_minutes,
			reauth_interval_minutes = EXCLUDED.reauth_interval_minutes, access_review_days = EXCLUDED.access_review_days,
			forbid_shared_accounts = EXCLUDED.forbid_shared_accounts, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		org, p.MinPasswordLength, p.PasswordClasses, p.PasswordMaxAgeDays, p.SessionIdleMinutes, p.ReauthIntervalMinutes,
		p.AccessReviewDays, p.ForbidSharedAccounts, by)
	policyCache.Delete(org)
	return err
}

// CheckPassword checks a password against the policy: its length in
// characters and how many of lower case, upper case, digits and other
// characters it uses.
func CheckPassword(p *Policy, pw string) error {
	if n := len([]rune(pw)); n < p.MinPasswordLength {
		return fmt.Errorf("the organization's policy asks for at least %d characters (got %d)", p.MinPasswordLength, n)
	}
	var lower, upper, digit, other bool
	for _, r := range pw {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	classes := 0
	for _, b := range []bool{lower, upper, digit, other} {
		if b {
			classes++
		}
	}
	if classes < p.PasswordClasses {
		return fmt.Errorf("the organization's policy asks for %d of: lower case, upper case, digits, other characters", p.PasswordClasses)
	}
	return nil
}

// Session verdicts.
const (
	SessionIdle   = "session_idle"
	SessionReauth = "session_reauth"
)

// SessionVerdict decides whether a session goes on: "" yes, SessionReauth
// when it began more than the re-authentication interval ago, SessionIdle
// when it was not used for longer than the idle timeout.
func SessionVerdict(p *Policy, issuedAt, lastSeen, now time.Time) string {
	if p.ReauthIntervalMinutes > 0 && !issuedAt.IsZero() && now.Sub(issuedAt) > time.Duration(p.ReauthIntervalMinutes)*time.Minute {
		return SessionReauth
	}
	if p.SessionIdleMinutes > 0 && !lastSeen.IsZero() && now.Sub(lastSeen) > time.Duration(p.SessionIdleMinutes)*time.Minute {
		return SessionIdle
	}
	return ""
}

type cachedPolicy struct {
	p  Policy
	at time.Time
}

var policyCache sync.Map // org -> cachedPolicy

// CachedPolicy reads a policy at most once a minute per organization: the
// session check runs on every request.
func CachedPolicy(ctx context.Context, db *sql.DB, org int) Policy {
	if v, ok := policyCache.Load(org); ok {
		if c := v.(cachedPolicy); time.Since(c.at) < time.Minute {
			return c.p
		}
	}
	p, err := GetPolicy(ctx, db, org)
	if err != nil {
		p = DefaultPolicy()
	}
	policyCache.Store(org, cachedPolicy{p: p, at: time.Now()})
	return p
}

// Sessions remembers when each session was last used, for the idle
// timeout. In memory, per server: after a failover a session's idle time
// starts again (the re-authentication interval does not, it is in the token).
type Sessions struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// Touch records a use of the session and returns the previous one.
func (s *Sessions) Touch(key string, now time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
	prev := s.seen[key]
	s.seen[key] = now
	if len(s.seen) > 20000 {
		for k, t := range s.seen {
			if now.Sub(t) > 25*time.Hour {
				delete(s.seen, k)
			}
		}
	}
	return prev
}

// ---- access reviews ------------------------------------------------------

// UserAccess is one user and what they may do, as reviewed.
type UserAccess struct {
	ID          int             `json:"id"`
	Username    string          `json:"username"`
	FullName    string          `json:"full_name"`
	Role        string          `json:"role"`
	Permissions json.RawMessage `json:"permissions"`
	MFA         bool            `json:"mfa"`
	Shared      bool            `json:"shared_account"`
	Locked      bool            `json:"locked"`
	LastLogin   *time.Time      `json:"last_login_at,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// Review is a periodic access review.
type Review struct {
	ID           int          `json:"id"`
	OrgID        int          `json:"org_id"`
	CreatedAt    time.Time    `json:"created_at"`
	DueAt        time.Time    `json:"due_at"`
	Status       string       `json:"status"`
	Snapshot     []UserAccess `json:"snapshot"`
	SnapshotHash string       `json:"snapshot_hash"`
	Notes        string       `json:"notes,omitempty"`
	CompletedAt  *time.Time   `json:"completed_at,omitempty"`
	CompletedBy  string       `json:"completed_by,omitempty"`
	SignatureID  *int64       `json:"signature_id,omitempty"`
}

// Snapshot lists an organization's users with their role, permissions and
// account state.
func Snapshot(ctx context.Context, db *sql.DB, org int) ([]UserAccess, error) {
	rows, err := db.QueryContext(ctx, `SELECT u.id, u.username, COALESCE(u.full_name, ''), u.role,
			COALESCE(to_jsonb(rp) - 'id' - 'user_id' - 'created_at' - 'updated_at', '{}'::jsonb),
			COALESCE(u.totp_enabled, false), COALESCE(u.shared_account, false),
			COALESCE(u.locked_until > NOW(), false), u.last_login_at, u.created_at
		FROM users u LEFT JOIN role_permissions rp ON rp.user_id = u.id
		WHERE u.org_id = $1 ORDER BY u.username`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []UserAccess{}
	for rows.Next() {
		var u UserAccess
		var perms []byte
		var last sql.NullTime
		if err := rows.Scan(&u.ID, &u.Username, &u.FullName, &u.Role, &perms, &u.MFA, &u.Shared, &u.Locked, &last, &u.CreatedAt); err != nil {
			return nil, err
		}
		u.Permissions = perms
		if last.Valid {
			t := last.Time.UTC()
			u.LastLogin = &t
		}
		u.CreatedAt = u.CreatedAt.UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

func snapshotHash(s []UserAccess) string {
	raw, _ := json.Marshal(s)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// CreateReview opens a review with the current snapshot, due in days.
func CreateReview(ctx context.Context, db *sql.DB, org, dueDays int) (*Review, error) {
	snap, err := Snapshot(ctx, db, org)
	if err != nil {
		return nil, err
	}
	if dueDays <= 0 {
		dueDays = 14
	}
	raw, _ := json.Marshal(snap)
	r := &Review{OrgID: org, Status: "open", Snapshot: snap, SnapshotHash: snapshotHash(snap)}
	err = db.QueryRowContext(ctx, `INSERT INTO compliance_access_reviews (org_id, due_at, snapshot, snapshot_hash)
		VALUES ($1, NOW() + make_interval(days => $2), $3, $4) RETURNING id, created_at, due_at`,
		org, dueDays, raw, r.SnapshotHash).Scan(&r.ID, &r.CreatedAt, &r.DueAt)
	return r, err
}

const reviewColumns = `id, org_id, created_at, due_at, status, snapshot, snapshot_hash, notes, completed_at, completed_by, signature_id`

func scanReview(sc interface{ Scan(...interface{}) error }) (*Review, error) {
	var r Review
	var raw []byte
	var done sql.NullTime
	var sig sql.NullInt64
	if err := sc.Scan(&r.ID, &r.OrgID, &r.CreatedAt, &r.DueAt, &r.Status, &raw, &r.SnapshotHash, &r.Notes, &done, &r.CompletedBy, &sig); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(raw, &r.Snapshot)
	if done.Valid {
		t := done.Time
		r.CompletedAt = &t
	}
	if sig.Valid {
		v := sig.Int64
		r.SignatureID = &v
	}
	return &r, nil
}

// GetReview reads one review of the organization.
func GetReview(ctx context.Context, db *sql.DB, org, id int) (*Review, error) {
	r, err := scanReview(db.QueryRowContext(ctx, `SELECT `+reviewColumns+` FROM compliance_access_reviews WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// ListReviews lists an organization's reviews, newest first, without their
// snapshots.
func ListReviews(ctx context.Context, db *sql.DB, org int) ([]Review, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+reviewColumns+` FROM compliance_access_reviews WHERE org_id = $1 ORDER BY created_at DESC, id DESC LIMIT 100`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Review{}
	for rows.Next() {
		r, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		r.Snapshot = nil
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ReviewContent is what a reviewer signs: the review and its snapshot.
func ReviewContent(r *Review) interface{} {
	return struct {
		ID           int    `json:"id"`
		OrgID        int    `json:"org_id"`
		SnapshotHash string `json:"snapshot_hash"`
	}{r.ID, r.OrgID, r.SnapshotHash}
}

// ErrConflict is a request that does not fit the record's state.
var ErrConflict = errors.New("conflict")

// CompleteReview closes an open review with its signature.
func CompleteReview(ctx context.Context, db *sql.DB, org, id int, signatureID int64, by, notes string) error {
	res, err := db.ExecContext(ctx, `UPDATE compliance_access_reviews SET status = 'completed', completed_at = NOW(),
		completed_by = $3, signature_id = $4, notes = $5 WHERE id = $1 AND org_id = $2 AND status = 'open'`, id, org, by, signatureID, notes)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: the review is not open", ErrConflict)
	}
	return nil
}

// ReviewsDue lists the organizations (among orgs) whose last review is
// older than their policy's interval and that have none open.
func ReviewsDue(ctx context.Context, db *sql.DB, skip map[int]bool) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT o.id FROM organizations o
		LEFT JOIN compliance_account_policy p ON p.org_id = o.id
		WHERE COALESCE(p.access_review_days, 90) > 0
		AND NOT EXISTS (SELECT 1 FROM compliance_access_reviews r WHERE r.org_id = o.id AND r.status = 'open')
		AND NOT EXISTS (SELECT 1 FROM compliance_access_reviews r WHERE r.org_id = o.id
			AND r.created_at > NOW() - make_interval(days => COALESCE(p.access_review_days, 90)))
		AND EXISTS (SELECT 1 FROM users u WHERE u.org_id = o.id)
		ORDER BY o.id`)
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
		if !skip[id] {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}
