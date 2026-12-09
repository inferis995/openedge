// Package push sends Web Push notifications (RFC 8030, message encryption
// RFC 8291, VAPID RFC 8292) to the browsers and phones on which a user
// installed the web UI and allowed notifications (docs/modules/MOBILE.md).
//
// The server has one VAPID key pair, generated at the first start and kept in
// push_vapid with the private key encrypted by ENCRYPTION_KEY, like every
// other secret of the platform. Without ENCRYPTION_KEY push is off: a private
// key in the clear in the database would let anybody who reads a backup sign
// pushes as this server.
//
// The alarm pipeline reaches it through the "push" channel of
// internal/notifications; the per-user subscriptions and preferences are
// read here, scoped by the user's organization.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// ErrNoEncryptionKey is why push is off when ENCRYPTION_KEY is not usable.
var ErrNoEncryptionKey = errors.New("web push is disabled: set ENCRYPTION_KEY (32 characters) so that the VAPID private key can be stored encrypted")

// sealedPrefix marks an encrypted private key (as internal/opcua does).
const sealedPrefix = "enc:"

// VAPID is the server's key pair, base64url without padding (the form
// PushManager.subscribe's applicationServerKey and webpush-go take).
type VAPID struct {
	Public  string
	Private string
}

// EnsureVAPID loads the key pair, generating and storing it the first time.
// Two servers starting together (high availability) both try to insert; the
// second keeps the first one's pair.
func EnsureVAPID(ctx context.Context, db *sql.DB) (*VAPID, error) {
	if !crypto.KeyConfigured() {
		return nil, ErrNoEncryptionKey
	}
	if v, err := loadVAPID(ctx, db); err == nil {
		return v, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return nil, fmt.Errorf("push: generating the VAPID keys: %w", err)
	}
	sealed, err := seal(priv)
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO push_vapid (id, public_key, private_key) VALUES (1, $1, $2)
		ON CONFLICT (id) DO NOTHING`, pub, sealed); err != nil {
		return nil, fmt.Errorf("push: storing the VAPID keys: %w", err)
	}
	log.Printf("[PUSH] generated the server's VAPID key pair")
	return loadVAPID(ctx, db)
}

func loadVAPID(ctx context.Context, db *sql.DB) (*VAPID, error) {
	var pub, stored string
	if err := db.QueryRowContext(ctx, `SELECT public_key, private_key FROM push_vapid WHERE id = 1`).Scan(&pub, &stored); err != nil {
		return nil, err
	}
	priv, err := open(stored)
	if err != nil {
		return nil, err
	}
	v := &VAPID{Public: pub, Private: priv}
	if err := v.Validate(); err != nil {
		return nil, err
	}
	return v, nil
}

// Validate checks the pair: a P-256 private scalar whose public point is the
// public key stored with it.
func (v *VAPID) Validate() error {
	privRaw, err := decodeB64(v.Private)
	if err != nil {
		return fmt.Errorf("push: the VAPID private key is not base64url: %w", err)
	}
	pubRaw, err := decodeB64(v.Public)
	if err != nil {
		return fmt.Errorf("push: the VAPID public key is not base64url: %w", err)
	}
	if len(privRaw) != 32 || len(pubRaw) != 65 || pubRaw[0] != 4 {
		return errors.New("push: the VAPID keys are not a P-256 pair")
	}
	k, err := ecdh.P256().NewPrivateKey(privRaw)
	if err != nil {
		return fmt.Errorf("push: the VAPID private key: %w", err)
	}
	if !bytes.Equal(k.PublicKey().Bytes(), pubRaw) {
		return errors.New("push: the VAPID public key does not match the private key")
	}
	return nil
}

func seal(priv string) (string, error) {
	enc, err := crypto.Encrypt(priv)
	if err != nil {
		return "", fmt.Errorf("push: encrypting the VAPID private key: %w", err)
	}
	return sealedPrefix + enc, nil
}

func open(stored string) (string, error) {
	ciphertext, ok := strings.CutPrefix(stored, sealedPrefix)
	if !ok {
		return "", errors.New("push: the stored VAPID private key is not encrypted")
	}
	plain, err := crypto.Decrypt(ciphertext)
	// Decrypt falls open (returns its input) for legacy plaintext settings; a
	// value with the prefix was encrypted, so getting it back is a failure.
	if err == nil && plain == ciphertext {
		err = errors.New("wrong or missing key")
	}
	if err != nil {
		return "", fmt.Errorf("push: the VAPID private key cannot be decrypted (was ENCRYPTION_KEY changed?): %w", err)
	}
	return plain, nil
}

// decodeB64 reads base64url with or without padding, and standard base64
// (some browsers' toJSON used it).
func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// Subject is the "sub" of the VAPID token: who the push services contact
// about this server. OPENEDGE_PUSH_SUBJECT ("mailto:ops@example.com" or an
// https URL); else OPENEDGE_PUBLIC_URL when it is https; else a placeholder
// address. Apple refuses tokens whose subject is a localhost URL.
func Subject() string {
	if s := strings.TrimSpace(os.Getenv("OPENEDGE_PUSH_SUBJECT")); s != "" {
		return normalizeSubject(s)
	}
	if u, err := url.Parse(strings.TrimSpace(os.Getenv("OPENEDGE_PUBLIC_URL"))); err == nil &&
		u.Scheme == "https" && u.Host != "" && !strings.HasPrefix(u.Hostname(), "localhost") {
		return u.Scheme + "://" + u.Host
	}
	return "push@openedge.invalid"
}

// normalizeSubject gives webpush-go what it expects: an https URL as is, an
// address without "mailto:" (it adds it).
func normalizeSubject(s string) string {
	if strings.HasPrefix(s, "https://") {
		return s
	}
	return strings.TrimPrefix(s, "mailto:")
}
