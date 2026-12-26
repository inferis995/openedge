// Package apikeys makes, checks and ends the keys machines call OpenEdge with
// (the X-API-Key header): an edge box, a calendar, a fire panel. A key belongs
// to one organization, opens only what its scopes name, and can end on a date.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

// What a key opens.
const (
	// Edge: an edge box, which reads its configuration (with the passwords of
	// its devices and of the broker), reports its health and asks for updates.
	Edge = "edge"
	// Occupancy: a calendar that sends its bookings.
	Occupancy = "occupancy"
	// SpecialSystems: a fire, intrusion or access system that sends its events.
	SpecialSystems = "special-systems"
	// Resources: a system that sends the bookings of the resources.
	Resources = "resources"
)

// Scopes are the valid ones.
var Scopes = []string{Edge, Occupancy, SpecialSystems, Resources}

// Key is a key without its secret, which only its owner has.
type Key struct {
	ID        int        `json:"id"`
	OrgID     int        `json:"org_id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"key_prefix"`
	Scopes    []string   `json:"scopes"`
	CreatedAt time.Time  `json:"created_at"`
	CreatedBy string     `json:"created_by"`
	ExpiresAt *time.Time `json:"expires_at"` // nil: never
	Expired   bool       `json:"expired"`
	// ExpiresSoon: the organization's administrators are being warned.
	ExpiresSoon bool       `json:"expires_soon"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	// The edge box the key was made for, 0 for the other keys and for those
	// made before boxes had an identity, which count as the only box.
	AgentID   int    `json:"edge_agent_id,omitempty"`
	AgentName string `json:"edge_agent_name,omitempty"`
}

// Queryer is a database or a transaction.
type Queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const maxName = 100

// InvalidError is a request for a key that cannot be made.
type InvalidError struct{ msg string }

func (e *InvalidError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &InvalidError{fmt.Sprintf(format, args...)}
}

// Create makes a key: OrgID, Name, Scopes, ExpiresAt, CreatedBy and AgentID
// are the caller's. The text of the key is returned here and never again.
func Create(ctx context.Context, q Queryer, k *Key) (string, error) {
	k.Name = strings.TrimSpace(k.Name)
	if k.Name == "" || len(k.Name) > maxName {
		return "", invalid("name: from 1 to %d characters", maxName)
	}
	if len(k.Scopes) == 0 {
		return "", invalid("scopes: at least one of %s", strings.Join(Scopes, ", "))
	}
	slices.Sort(k.Scopes)
	k.Scopes = slices.Compact(k.Scopes)
	for _, s := range k.Scopes {
		if !slices.Contains(Scopes, s) {
			return "", invalid("scopes: %q is not one of %s", s, strings.Join(Scopes, ", "))
		}
	}
	if k.ExpiresAt != nil && !k.ExpiresAt.After(time.Now()) {
		return "", invalid("expires_at: a time to come, or nothing for a key that does not expire")
	}

	// oe_PPPPPPPP_RRRRRRRRRRRRRRRRRRRRRRRRRRRRRRRR: the prefix finds the key and
	// names it in the lists, the rest is the secret.
	random := make([]byte, 20)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	k.Prefix = "oe_" + hex.EncodeToString(random[:4])
	text := k.Prefix + "_" + hex.EncodeToString(random[4:])
	err := q.QueryRowContext(ctx, `INSERT INTO org_api_keys (org_id, name, key_prefix, key_hash, scopes, expires_at, created_by, edge_agent_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, 0)) RETURNING id, created_at`,
		k.OrgID, k.Name, k.Prefix, hash(text), pq.Array(k.Scopes), k.ExpiresAt, k.CreatedBy, k.AgentID).Scan(&k.ID, &k.CreatedAt)
	if err != nil {
		return "", err
	}
	return text, nil
}

func hash(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// ErrUnknown is a text that is no key, or the one of a revoked key.
var ErrUnknown = errors.New("invalid or revoked API key")

// ExpiredError is a key past its date.
type ExpiredError struct{ At time.Time }

func (e *ExpiredError) Error() string {
	return "this API key expired on " + e.At.UTC().Format(time.DateOnly) + ": make a new one in the organization's settings"
}

// ScopeError is a valid key used for something it does not open.
type ScopeError struct {
	Want string
	Has  []string
}

func (e *ScopeError) Error() string {
	return fmt.Sprintf("this API key does not open %q, only %s: make one with that permission in the organization's settings",
		e.Want, strings.Join(e.Has, ", "))
}

// Check is the key with this text, if it opens scope.
func Check(ctx context.Context, db *sql.DB, text, scope string) (*Key, error) {
	parts := strings.SplitN(text, "_", 3)
	if len(parts) != 3 || parts[0] != "oe" {
		return nil, ErrUnknown
	}
	k := &Key{Prefix: "oe_" + parts[1]}
	var agent sql.NullInt64
	var stale bool
	err := db.QueryRowContext(ctx, `SELECT id, org_id, name, scopes, expires_at, COALESCE(expires_at <= NOW(), FALSE), edge_agent_id,
			COALESCE(last_used_at < NOW() - INTERVAL '1 minute', TRUE)
		FROM org_api_keys WHERE key_prefix = $1 AND key_hash = $2 AND revoked_at IS NULL`, k.Prefix, hash(text)).
		Scan(&k.ID, &k.OrgID, &k.Name, pq.Array(&k.Scopes), &k.ExpiresAt, &k.Expired, &agent, &stale)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrUnknown
	case err != nil:
		return nil, err
	case k.Expired:
		return nil, &ExpiredError{At: *k.ExpiresAt}
	case !slices.Contains(k.Scopes, scope):
		return nil, &ScopeError{Want: scope, Has: k.Scopes}
	}
	k.AgentID = int(agent.Int64)
	if stale {
		// Which keys are in use is good to know, and no reason to refuse one.
		_, _ = db.ExecContext(ctx, `UPDATE org_api_keys SET last_used_at = NOW() WHERE id = $1`, k.ID)
	}
	return k, nil
}

// List is every key of an organization that was not revoked, the expired ones
// included.
func List(ctx context.Context, db *sql.DB, org int) ([]Key, error) {
	rows, err := db.QueryContext(ctx, `SELECT k.id, k.org_id, k.name, k.key_prefix, k.scopes, k.created_at, k.created_by, k.expires_at,
			COALESCE(k.expires_at <= NOW(), FALSE), COALESCE(k.expires_at > NOW() AND k.expires_at <= NOW() + make_interval(days => $2), FALSE),
			k.last_used_at, COALESCE(k.edge_agent_id, 0), COALESCE(a.name, '')
		FROM org_api_keys k LEFT JOIN edge_agents a ON a.id = k.edge_agent_id
		WHERE k.org_id = $1 AND k.revoked_at IS NULL ORDER BY k.created_at DESC, k.id DESC`, org, warnDays[0])
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	keys := []Key{}
	for rows.Next() {
		var k Key
		if err := rows.Scan(&k.ID, &k.OrgID, &k.Name, &k.Prefix, pq.Array(&k.Scopes), &k.CreatedAt, &k.CreatedBy, &k.ExpiresAt,
			&k.Expired, &k.ExpiresSoon, &k.LastUsedAt, &k.AgentID, &k.AgentName); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// Revoke ends a key now. It returns the key, or ErrUnknown.
func Revoke(ctx context.Context, db *sql.DB, org, id int) (*Key, error) {
	k := &Key{ID: id, OrgID: org}
	err := db.QueryRowContext(ctx, `UPDATE org_api_keys SET revoked_at = NOW() WHERE id = $1 AND org_id = $2 AND revoked_at IS NULL
		RETURNING name, key_prefix, scopes`, id, org).Scan(&k.Name, &k.Prefix, pq.Array(&k.Scopes))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnknown
	}
	if err != nil {
		return nil, err
	}
	return k, nil
}
