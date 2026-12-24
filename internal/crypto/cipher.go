package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
)

// keyLen is the AES-256 key size. ENCRYPTION_KEY must be exactly this many bytes.
const keyLen = 32

// ErrNoEncryptionKey is returned by Encrypt (and by ValidateKey) when ENCRYPTION_KEY
// is missing or is not exactly 32 bytes. Previously Encrypt silently returned the
// plaintext with a nil error, so callers storing MQTT/cloud credentials in
// global_settings could not tell an encrypted value from one stored raw. Failing
// loudly is the only way the caller can surface the problem.
var ErrNoEncryptionKey = errors.New("crypto: ENCRYPTION_KEY is not set or is not exactly 32 bytes (AES-256) — secrets cannot be encrypted")

// key returns the configured AES-256 key, or ok=false if it is unusable.
func key() ([]byte, bool) {
	k := os.Getenv("ENCRYPTION_KEY")
	if len(k) != keyLen {
		return nil, false
	}
	return []byte(k), true
}

// KeyConfigured reports whether a usable AES-256 ENCRYPTION_KEY is present.
func KeyConfigured() bool {
	_, ok := key()
	return ok
}

// ValidateKey returns ErrNoEncryptionKey when no usable ENCRYPTION_KEY is configured.
// Intended to be called once at startup so an operator learns about a misconfigured
// key before any credential is written, instead of discovering plaintext in the DB later.
func ValidateKey() error {
	if !KeyConfigured() {
		return ErrNoEncryptionKey
	}
	return nil
}

// processKey stands in for ENCRYPTION_KEY where there is none.
var processKey = func() []byte {
	b := make([]byte, keyLen)
	_, _ = rand.Read(b)
	return b
}()

// Mark is a short fingerprint of a secret for one purpose, to tell later
// whether something was set from this one. It is keyed with ENCRYPTION_KEY, so
// that who reads it cannot try passwords against it; without a key it is good
// for this process only.
func Mark(purpose string, parts ...string) string {
	k, ok := key()
	if !ok {
		k = processKey
	}
	h := hmac.New(sha256.New, k)
	for _, p := range append([]string{"mark/" + purpose}, parts...) {
		_, _ = fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Encrypt encrypts plain text using AES-GCM and the ENCRYPTION_KEY env var.
// ENCRYPTION_KEY must be a 32-character string (32 bytes = AES-256).
// It returns ErrNoEncryptionKey rather than silently passing the plaintext through.
func Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil // Nothing to encrypt
	}

	k, ok := key()
	if !ok {
		// Fail closed: never hand back an "encrypted" value that is actually plaintext.
		log.Printf("[CRYPTO] ERROR: refusing to encrypt — %v", ErrNoEncryptionKey)
		return "", ErrNoEncryptionKey
	}
	return encryptWith(k, plaintext)
}

func encryptWith(k []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	// Return base64 URL encoded
	return base64.URLEncoding.EncodeToString(ciphertext), nil
}

// errNotOurs is open's error for text that is not what Encrypt writes.
var errNotOurs = errors.New("crypto: not an encrypted value")

// openWith is the opposite of encryptWith, with no fallback.
func openWith(k []byte, encrypted string) (string, error) {
	data, err := base64.URLEncoding.DecodeString(encrypted)
	if err != nil {
		return "", errNotOurs
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errNotOurs
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", ErrWrongKey
	}
	return string(plain), nil
}

// Decrypt decrypts an AES-GCM base64 encoded string using the ENCRYPTION_KEY env var.
// ENCRYPTION_KEY must be a 32-character string (32 bytes = AES-256).
//
// Legacy values written before encryption was configured are stored raw, so every
// path that cannot decrypt returns the input unchanged — otherwise existing
// deployments would lose access to their settings. Each of those fall-open paths
// is logged, so that an operator can spot values that are sitting in the database
// in the clear. A new column uses Seal and Open, which can tell the two apart.
func Decrypt(encryptedStr string) (string, error) {
	if encryptedStr == "" {
		return "", nil
	}
	k, ok := key()
	if !ok {
		log.Printf("[CRYPTO] WARN: reading setting without decryption — %v", ErrNoEncryptionKey)
		return encryptedStr, nil
	}
	plain, err := openWith(k, encryptedStr)
	switch {
	case err == nil:
		return plain, nil
	case errors.Is(err, errNotOurs):
		log.Printf("[CRYPTO] WARN: stored value is not an encrypted one — treating as legacy plaintext (stored unencrypted)")
	default:
		// Either the key rotated (real data loss) or this is legacy plaintext that
		// happened to base64-decode. Both are worth an operator's attention.
		log.Printf("[CRYPTO] WARN: AES-GCM open failed — treating as legacy plaintext; if ENCRYPTION_KEY was rotated this value is unrecoverable")
	}
	return encryptedStr, nil
}
