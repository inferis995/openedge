package sso

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// ErrNotFound: the organization has no identity provider (or, for a
// sign-in, no enabled one).
var ErrNotFound = errors.New("sso: no identity provider configured")

// ErrAmbiguous: more than one organization claims the e-mail domain.
var ErrAmbiguous = errors.New("sso: more than one organization claims this e-mail domain")

// ErrIdentityConflict: the e-mail address belongs to a user already linked
// to another account of the same provider.
var ErrIdentityConflict = errors.New("identity_conflict")

// Store keeps the organizations' identity providers (oidc_providers) and the
// users' links to them (sso_identities). Every query is scoped by org_id.
type Store struct {
	DB *sql.DB
}

const selectConfig = `SELECT org_id, enabled, COALESCE(slug, ''), issuer_url, client_id, client_secret_enc,
	scopes, allowed_domains, email_claim, name_claim, username_claim, groups_claim, role_mappings,
	default_role, auto_provision, sso_required, require_verified_email, callback_name, updated_at, updated_by
	FROM oidc_providers `

func scanConfig(row interface{ Scan(...any) error }) (*Config, error) {
	var c Config
	var secret, scopes string
	var domains pq.StringArray
	var mappings []byte
	var updated time.Time
	if err := row.Scan(&c.OrgID, &c.Enabled, &c.Slug, &c.IssuerURL, &c.ClientID, &secret,
		&scopes, &domains, &c.EmailClaim, &c.NameClaim, &c.UsernameClaim, &c.GroupsClaim, &mappings,
		&c.DefaultRole, &c.AutoProvision, &c.SSORequired, &c.RequireVerifiedEmail, &c.CallbackName,
		&updated, &c.UpdatedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.Scopes = strings.Fields(scopes)
	c.AllowedDomains = []string(domains)
	if c.AllowedDomains == nil {
		c.AllowedDomains = []string{}
	}
	c.RoleMappings = []RoleMapping{}
	if len(mappings) > 0 {
		if err := json.Unmarshal(mappings, &c.RoleMappings); err != nil {
			return nil, fmt.Errorf("role_mappings: %w", err)
		}
	}
	c.HasClientSecret = secret != ""
	if secret != "" {
		plain, err := crypto.Decrypt(secret)
		if err != nil {
			return nil, fmt.Errorf("client secret cannot be decrypted (ENCRYPTION_KEY changed?): %w", err)
		}
		c.ClientSecret = plain
	}
	c.UpdatedAt = updated.UTC().Format(time.RFC3339)
	return &c, nil
}

// Get is the organization's configuration, enabled or not.
func (s *Store) Get(ctx context.Context, orgID int) (*Config, error) {
	return scanConfig(s.DB.QueryRowContext(ctx, selectConfig+`WHERE org_id = $1`, orgID))
}

// Enabled is the organization's configuration when it is enabled.
func (s *Store) Enabled(ctx context.Context, orgID int) (*Config, error) {
	return scanConfig(s.DB.QueryRowContext(ctx, selectConfig+`WHERE org_id = $1 AND enabled`, orgID))
}

// BySlug is the enabled configuration of the organization with this code.
func (s *Store) BySlug(ctx context.Context, slug string) (*Config, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if slug == "" {
		return nil, ErrNotFound
	}
	return scanConfig(s.DB.QueryRowContext(ctx, selectConfig+`WHERE slug = $1 AND enabled`, slug))
}

// ByEmailDomain is the enabled configuration that allows this e-mail domain.
func (s *Store) ByEmailDomain(ctx context.Context, domain string) (*Config, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return nil, ErrNotFound
	}
	rows, err := s.DB.QueryContext(ctx, selectConfig+`WHERE enabled AND $1 = ANY(allowed_domains) LIMIT 2`, domain)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var found []*Config
	for rows.Next() {
		c, err := scanConfig(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	switch len(found) {
	case 0:
		return nil, ErrNotFound
	case 1:
		return found[0], nil
	}
	return nil, ErrAmbiguous
}

// Save writes the organization's configuration (normalised by the caller).
// newSecret nil or empty keeps the stored client secret; a new one is
// encrypted with ENCRYPTION_KEY and refused when there is no key: a secret
// is never stored in the clear.
func (s *Store) Save(ctx context.Context, c *Config, newSecret *string, by string) error {
	return s.save(ctx, c, newSecret, by, false)
}

// SaveAsPlatformAdmin is Save by a platform administrator, who may give an
// organization an e-mail domain other organizations' users have.
func (s *Store) SaveAsPlatformAdmin(ctx context.Context, c *Config, newSecret *string, by string) error {
	return s.save(ctx, c, newSecret, by, true)
}

func (s *Store) save(ctx context.Context, c *Config, newSecret *string, by string, platformAdmin bool) error {
	// An e-mail domain routes a sign-in to one organization: two claiming
	// the same one would make the routing a matter of chance.
	if len(c.AllowedDomains) > 0 {
		var other int
		err := s.DB.QueryRowContext(ctx, `SELECT org_id FROM oidc_providers
			WHERE org_id <> $1 AND allowed_domains && $2 LIMIT 1`, c.OrgID, pq.Array(c.AllowedDomains)).Scan(&other)
		if err == nil {
			return invalid("another organization already uses one of these e-mail domains")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Nor may an organization's admin claim a domain whose addresses
		// belong to another organization's users: a sign-in typed with
		// such an address would be routed to this organization's provider.
		// A platform administrator decides that case.
		if !platformAdmin {
			err := s.DB.QueryRowContext(ctx, `SELECT org_id FROM users
				WHERE org_id IS NOT NULL AND org_id <> $1 AND email IS NOT NULL
				AND lower(split_part(email, '@', 2)) = ANY($2) LIMIT 1`, c.OrgID, pq.Array(c.AllowedDomains)).Scan(&other)
			if err == nil {
				return invalid("users of another organization have addresses in one of these e-mail domains: ask a platform administrator")
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
	}
	secretSet := newSecret != nil && *newSecret != ""
	enc := ""
	if secretSet {
		var err error
		if enc, err = crypto.Encrypt(*newSecret); err != nil {
			return fmt.Errorf("%w: the client secret cannot be stored encrypted: set ENCRYPTION_KEY (32 characters) on the server", ErrInvalid)
		}
	}
	mappings, err := json.Marshal(c.RoleMappings)
	if err != nil {
		return err
	}
	if c.AllowedDomains == nil {
		c.AllowedDomains = []string{}
	}
	var slug any
	if c.Slug != "" {
		slug = c.Slug
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO oidc_providers (org_id, enabled, slug, issuer_url, client_id, client_secret_enc, scopes,
			allowed_domains, email_claim, name_claim, username_claim, groups_claim, role_mappings, default_role,
			auto_provision, sso_required, require_verified_email, callback_name, updated_at, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, NOW(), $19)
		ON CONFLICT (org_id) DO UPDATE SET
			enabled = EXCLUDED.enabled, slug = EXCLUDED.slug, issuer_url = EXCLUDED.issuer_url,
			client_id = EXCLUDED.client_id,
			client_secret_enc = CASE WHEN $20 THEN EXCLUDED.client_secret_enc ELSE oidc_providers.client_secret_enc END,
			scopes = EXCLUDED.scopes, allowed_domains = EXCLUDED.allowed_domains,
			email_claim = EXCLUDED.email_claim, name_claim = EXCLUDED.name_claim,
			username_claim = EXCLUDED.username_claim, groups_claim = EXCLUDED.groups_claim,
			role_mappings = EXCLUDED.role_mappings, default_role = EXCLUDED.default_role,
			auto_provision = EXCLUDED.auto_provision, sso_required = EXCLUDED.sso_required,
			require_verified_email = EXCLUDED.require_verified_email,
			callback_name = EXCLUDED.callback_name, updated_at = NOW(), updated_by = EXCLUDED.updated_by`,
		c.OrgID, c.Enabled, slug, c.IssuerURL, c.ClientID, enc, strings.Join(c.Scopes, " "),
		pq.Array(c.AllowedDomains), c.EmailClaim, c.NameClaim, c.UsernameClaim, c.GroupsClaim, mappings,
		c.DefaultRole, c.AutoProvision, c.SSORequired, c.RequireVerifiedEmail, c.CallbackName, by, secretSet)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return invalid("the organization code is already used by another organization")
	}
	return err
}

// Delete removes the organization's configuration. The users' links go
// with it; the users stay.
func (s *Store) Delete(ctx context.Context, orgID int) error {
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM sso_identities WHERE org_id = $1`, orgID); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM oidc_providers WHERE org_id = $1`, orgID)
	return err
}

// ssoPasswordHash is not a bcrypt hash of anything: a user created by
// single sign-on has no password and cannot sign in with one.
const ssoPasswordHash = "$2a$10$SSONOLOGINXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX"

// Resolution is the user a sign-in resolved to.
type Resolution struct {
	UserID      int
	Username    string
	Role        string
	Created     bool
	RoleChanged bool
	PrevRole    string
}

// ResolveUser finds the organization's user for a vouched-for identity:
// first by the provider's (issuer, subject), then by e-mail address within
// the organization (and links them); else creates one when the
// organization provisions automatically. With a group mapping the role
// follows the provider's groups, and a change retires the user's open
// sessions (token_version). Only users of cfg.OrgID are ever matched: a
// global administrator (org_id NULL) is out of reach of an organization's
// identity provider.
func (s *Store) ResolveUser(ctx context.Context, cfg *Config, id *Identity, d *Decision) (*Resolution, error) {
	if cfg.OrgID <= 0 {
		return nil, errors.New("sso: no organization")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	r := &Resolution{}
	err = tx.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.role FROM sso_identities i JOIN users u ON u.id = i.user_id
		WHERE i.org_id = $1 AND i.issuer = $2 AND i.subject = $3 AND u.org_id = $1`,
		cfg.OrgID, id.Issuer, id.Subject).Scan(&r.UserID, &r.Username, &r.Role)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `
			SELECT id, username, role FROM users
			WHERE org_id = $1 AND lower(email) = $2 ORDER BY id LIMIT 1`,
			cfg.OrgID, id.Email).Scan(&r.UserID, &r.Username, &r.Role)
		if err == nil {
			// Already linked to another account of this provider: the
			// address was re-assigned at the provider, or someone else
			// claims it. Not the same person as far as we can tell.
			var linked bool
			if qerr := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sso_identities
				WHERE org_id = $1 AND issuer = $2 AND user_id = $3 AND subject <> $4)`,
				cfg.OrgID, id.Issuer, r.UserID, id.Subject).Scan(&linked); qerr != nil {
				return nil, qerr
			}
			if linked {
				return nil, ErrIdentityConflict
			}
		}
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if !cfg.AutoProvision {
			return nil, ErrNotProvisioned
		}
		if err := s.createUser(ctx, tx, cfg, id, d, r); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if d.SyncRole && d.Role != "" && d.Role != r.Role {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET role = $1,
				token_version = COALESCE(token_version, 0) + 1 WHERE id = $2 AND org_id = $3`,
				d.Role, r.UserID, cfg.OrgID); err != nil {
				return nil, fmt.Errorf("role sync: %w", err)
			}
			r.PrevRole, r.Role, r.RoleChanged = r.Role, d.Role, true
		}
		if id.Name != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET full_name = $1 WHERE id = $2 AND org_id = $3
				AND full_name IS DISTINCT FROM $1`, id.Name, r.UserID, cfg.OrgID); err != nil {
				return nil, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO sso_identities (org_id, issuer, subject, user_id, last_login_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (org_id, issuer, subject) DO UPDATE SET last_login_at = NOW()`,
		cfg.OrgID, id.Issuer, id.Subject, r.UserID); err != nil {
		return nil, fmt.Errorf("link identity: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) createUser(ctx context.Context, tx *sql.Tx, cfg *Config, id *Identity, d *Decision, r *Resolution) error {
	base := Username(id)
	name := id.Name
	if name == "" {
		name = base
	}
	candidates := []string{base, fmt.Sprintf("%s-%d", base, cfg.OrgID)}
	for i := 0; i < 3; i++ {
		b := make([]byte, 3)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		candidates = append(candidates, base+"-"+hex.EncodeToString(b))
	}
	for _, u := range candidates {
		// ON CONFLICT DO NOTHING: a taken username (unique across the
		// platform) moves on to the next candidate without aborting the
		// transaction.
		err := tx.QueryRowContext(ctx, `
			INSERT INTO users (username, password_hash, role, full_name, org_id, email)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT DO NOTHING
			RETURNING id`, u, ssoPasswordHash, d.Role, name, cfg.OrgID, id.Email).Scan(&r.UserID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("create user: %w", err)
		}
		r.Username, r.Role, r.Created = u, d.Role, true
		return nil
	}
	return errors.New("create user: no free username")
}

// ErrorCode is the short code of a refusal, for the audit and the login page.
func ErrorCode(err error) string {
	for _, e := range []error{ErrNoEmail, ErrEmailUnverified, ErrDomain, ErrNoGroup, ErrNotProvisioned, ErrIdentityConflict} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if errors.Is(err, ErrNonce) {
		return "invalid_token"
	}
	return "sso_failed"
}
