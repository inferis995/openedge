package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// sealedPrefix marks a stored value as encrypted by Seal, so that a value that
// cannot be read is an error, and not the encrypted text taken for a password.
const sealedPrefix = "enc:v1:"

// ErrWrongKey is returned by Open for a value sealed with another
// ENCRYPTION_KEY than the one in use.
var ErrWrongKey = errors.New("crypto: the value was encrypted with another ENCRYPTION_KEY")

// Seal encrypts a secret for a column that may also hold plain values from
// before it was encrypted. An installation without an ENCRYPTION_KEY keeps
// working, with the value stored as it is: core-api says so at startup.
func Seal(plaintext string) (string, error) {
	k, _ := key()
	return seal(k, plaintext)
}

// Open is the secret behind a value of a column written with Seal. A value
// stored before that comes back as it is.
func Open(stored string) (string, error) {
	k, _ := key()
	return unseal(k, stored)
}

// Sealed reports whether a stored value was encrypted by Seal or SealWith.
func Sealed(stored string) bool { return strings.HasPrefix(stored, sealedPrefix) }

// GatewayKey is the key of one gateway's secrets, derived from ENCRYPTION_KEY.
// It is what the gateway's driver is given: with it a driver reads its own
// device's password, and nobody else's. Empty without an ENCRYPTION_KEY.
func GatewayKey(gatewayID int) string {
	k, ok := key()
	if !ok {
		return ""
	}
	h := hmac.New(sha256.New, k)
	_, _ = fmt.Fprintf(h, "gateway/%d", gatewayID)
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// SealWith and OpenWith are Seal and Open with a key made by GatewayKey.
func SealWith(derived, plaintext string) (string, error) {
	k, err := derivedKey(derived)
	if err != nil {
		return "", err
	}
	return seal(k, plaintext)
}

// OpenWith is Open with a key made by GatewayKey.
func OpenWith(derived, stored string) (string, error) {
	k, err := derivedKey(derived)
	if err != nil {
		return "", err
	}
	return unseal(k, stored)
}

func derivedKey(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	k, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(k) != keyLen {
		return nil, errors.New("crypto: not a derived key")
	}
	return k, nil
}

func seal(k []byte, plaintext string) (string, error) {
	if plaintext == "" || k == nil {
		return plaintext, nil
	}
	enc, err := encryptWith(k, plaintext)
	if err != nil {
		return "", err
	}
	return sealedPrefix + enc, nil
}

func unseal(k []byte, stored string) (string, error) {
	enc, sealed := strings.CutPrefix(stored, sealedPrefix)
	if !sealed {
		return stored, nil
	}
	if k == nil {
		return "", ErrNoEncryptionKey
	}
	plain, err := openWith(k, enc)
	if err != nil {
		return "", ErrWrongKey
	}
	return plain, nil
}
