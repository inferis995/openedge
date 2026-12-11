package db

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// MigrateSSO creates the tables of enterprise single sign-on over standard
// OpenID Connect (internal/auth/sso, docs/modules/SSO.md):
//
//   - oidc_providers: one identity provider per organization (issuer with
//     discovery, client, claim mapping, group→role mapping, policy). The
//     client secret is stored encrypted with ENCRYPTION_KEY and never
//     returned by the API;
//   - sso_identities: the link between a user and the (issuer, subject) the
//     identity provider knows them by, so a changed e-mail address at the
//     provider does not create a second account.
//
// The provider-specific configurations of sso_providers (Google, Azure AD)
// are carried over once into oidc_providers and then removed from the old
// table, so a configuration an administrator later deletes does not come
// back at the next start. Idempotent.
func MigrateSSO(ctx context.Context, db *sql.DB) {
	for _, q := range ssoTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: sso migration: %v", err)
		}
	}
	if err := migrateLegacySSOProviders(ctx, db); err != nil {
		log.Printf("Warning: sso legacy providers migration: %v", err)
	}
}

var ssoTables = []string{
	`CREATE TABLE IF NOT EXISTS oidc_providers (
		org_id                 INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		enabled                BOOLEAN NOT NULL DEFAULT true,
		slug                   TEXT UNIQUE,
		issuer_url             TEXT NOT NULL,
		client_id              TEXT NOT NULL,
		client_secret_enc      TEXT NOT NULL DEFAULT '',
		scopes                 TEXT NOT NULL DEFAULT 'openid email profile',
		allowed_domains        TEXT[] NOT NULL DEFAULT '{}',
		email_claim            TEXT NOT NULL DEFAULT 'email',
		name_claim             TEXT NOT NULL DEFAULT 'name',
		username_claim         TEXT NOT NULL DEFAULT 'preferred_username',
		groups_claim           TEXT NOT NULL DEFAULT '',
		role_mappings          JSONB NOT NULL DEFAULT '[]',
		default_role           TEXT NOT NULL DEFAULT 'user' CHECK (default_role IN ('', 'user', 'assessor', 'admin')),
		auto_provision         BOOLEAN NOT NULL DEFAULT true,
		sso_required           BOOLEAN NOT NULL DEFAULT false,
		require_verified_email BOOLEAN NOT NULL DEFAULT true,
		callback_name          TEXT NOT NULL DEFAULT 'oidc',
		created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by             TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_oidc_providers_domains ON oidc_providers USING GIN (allowed_domains)`,
	`CREATE TABLE IF NOT EXISTS sso_identities (
		org_id        INT  NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		issuer        TEXT NOT NULL,
		subject       TEXT NOT NULL,
		user_id       INT  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_login_at TIMESTAMPTZ,
		PRIMARY KEY (org_id, issuer, subject)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_sso_identities_user ON sso_identities (user_id)`,
}

// legacySSO is a row of the old provider-specific table.
type legacySSO struct {
	orgID                      int
	provider, clientID, secret string
	tenantID, domainHint       string
	enabled                    bool
}

// migrateLegacySSOProviders moves each organization's Google / Azure AD
// configuration into oidc_providers, as the equivalent OpenID Connect issuer.
// The old callback URL (/api/auth/sso/google|azure/callback) is kept through
// callback_name, so nothing has to change at the identity provider.
//
//   - Google: issuer https://accounts.google.com. The issuer is shared by
//     every Google account in the world, so without a domain the
//     configuration is carried over with auto-provisioning off: existing
//     users keep signing in, strangers are not created.
//   - Azure AD with a tenant: issuer https://login.microsoftonline.com/<tenant>/v2.0.
//     Entra's ID token omits email_verified; the tenant is pinned by the
//     issuer check, so the e-mail is trusted without it.
//   - Azure AD without a tenant ("common", any tenant in the world) cannot be
//     verified against a single issuer: carried over disabled, to be completed
//     by an administrator.
func migrateLegacySSOProviders(ctx context.Context, db *sql.DB) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('sso_providers') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := db.QueryContext(ctx, `
		SELECT p.org_id, p.provider, p.client_id, p.client_secret,
		       COALESCE(p.tenant_id, ''), COALESCE(p.domain_hint, ''), p.enabled
		FROM sso_providers p
		WHERE NOT EXISTS (SELECT 1 FROM oidc_providers o WHERE o.org_id = p.org_id)
		ORDER BY p.org_id, p.enabled DESC, p.provider`)
	if err != nil {
		return err
	}
	var legacy []legacySSO
	for rows.Next() {
		var l legacySSO
		if err := rows.Scan(&l.orgID, &l.provider, &l.clientID, &l.secret, &l.tenantID, &l.domainHint, &l.enabled); err != nil {
			_ = rows.Close()
			return err
		}
		legacy = append(legacy, l)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	done := map[int]bool{}
	for _, l := range legacy {
		if done[l.orgID] {
			continue // the first (enabled first) wins; the others go with it
		}
		done[l.orgID] = true
		if err := migrateLegacySSO(ctx, db, &l); err != nil {
			log.Printf("Warning: sso legacy provider of org %d: %v", l.orgID, err)
		}
	}
	return nil
}

func migrateLegacySSO(ctx context.Context, db *sql.DB, l *legacySSO) error {
	issuer := ""
	enabled := l.enabled
	autoProvision := true
	verified := true
	domains := []string{}
	if d := strings.ToLower(strings.TrimSpace(l.domainHint)); d != "" {
		domains = []string{d}
	}
	switch l.provider {
	case "google":
		issuer = "https://accounts.google.com"
		if len(domains) == 0 {
			autoProvision = false
			log.Printf("[SSO] org %d: Google sign-in carried over without a domain: auto-provisioning is off until allowed domains are set", l.orgID)
		}
	case "azure":
		verified = false
		if t := strings.TrimSpace(l.tenantID); t != "" && t != "common" && t != "organizations" {
			issuer = "https://login.microsoftonline.com/" + t + "/v2.0"
		} else {
			issuer = "https://login.microsoftonline.com/common/v2.0"
			enabled = false
			log.Printf("[SSO] org %d: Azure AD sign-in without a tenant cannot be verified: carried over DISABLED, set the tenant's issuer", l.orgID)
		}
	default:
		return errors.New("unknown provider " + l.provider)
	}
	secret, err := crypto.Encrypt(l.secret)
	if err != nil {
		// No ENCRYPTION_KEY: the value stays as it was in the old table, and
		// crypto.Decrypt reads it as a legacy plaintext value. It is encrypted
		// the next time an administrator saves the configuration.
		secret = l.secret
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO oidc_providers (org_id, enabled, issuer_url, client_id, client_secret_enc,
			allowed_domains, auto_provision, require_verified_email, callback_name, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'migration')
		ON CONFLICT (org_id) DO NOTHING`,
		l.orgID, enabled, issuer, l.clientID, secret, pq.Array(domains), autoProvision, verified, l.provider); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sso_providers WHERE org_id = $1`, l.orgID); err != nil {
		return err
	}
	return tx.Commit()
}
