// Package signer holds the key the Compliance pack signs with: the daily
// anchors of the audit chains, the manifests of the retention archives, the
// history integrity proofs and the validation pack. Ed25519.
//
// The key is, in order: the 32-byte seed in the file named by
// OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE (base64 or raw), or a seed derived
// from JWT_SECRET, so that both servers of an active/standby pair sign
// with the same key without anything else to distribute. The public key is
// published (GET /api/compliance/audit/signing-key) and printed in every
// signed document: whoever keeps a copy of it at validation time can check
// any later signature offline.
package signer

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

var (
	once sync.Once
	key  ed25519.PrivateKey
	src  string
	err  error
)

// Source says where the key came from: "file" or "jwt_secret".
func Source() string {
	load()
	return src
}

func load() {
	once.Do(func() {
		if path := os.Getenv("OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE"); path != "" {
			raw, rerr := os.ReadFile(path) // #nosec G304 -- a path the administrator configures
			if rerr != nil {
				err = fmt.Errorf("signing key file: %w", rerr)
				return
			}
			seed := []byte(strings.TrimSpace(string(raw)))
			if len(seed) != ed25519.SeedSize {
				dec, derr := base64.StdEncoding.DecodeString(string(seed))
				if derr != nil || len(dec) != ed25519.SeedSize {
					err = errors.New("signing key file: want a 32-byte Ed25519 seed (raw or base64)")
					return
				}
				seed = dec
			}
			key, src = ed25519.NewKeyFromSeed(seed), "file"
			return
		}
		secret := os.Getenv("JWT_SECRET")
		if secret == "" {
			err = errors.New("no signing key: set OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE or JWT_SECRET")
			return
		}
		seed := sha256.Sum256([]byte("openedge-compliance-signing-key-v1\x00" + secret))
		key, src = ed25519.NewKeyFromSeed(seed[:]), "jwt_secret"
	})
}

// Sign signs data; the signature is base64.
func Sign(data []byte) (string, error) {
	load()
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, data)), nil
}

// PublicKey is the public key, base64.
func PublicKey() string {
	load()
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

// Fingerprint is the first 16 bytes of the public key's SHA-256, in hex:
// what a person compares.
func Fingerprint() string {
	return FingerprintOf(PublicKey())
}

// FingerprintOf is the fingerprint of a base64 public key.
func FingerprintOf(pub string) string {
	raw, derr := base64.StdEncoding.DecodeString(pub)
	if derr != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// Verify checks a base64 signature of data under a base64 public key.
func Verify(pub string, data []byte, sig string) bool {
	raw, derr := base64.StdEncoding.DecodeString(pub)
	if derr != nil || len(raw) != ed25519.PublicKeySize {
		return false
	}
	s, serr := base64.StdEncoding.DecodeString(sig)
	if serr != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(raw), data, s)
}
