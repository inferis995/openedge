package reports

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Signed download links.
//
// A report too big to attach goes out as a link that works without signing
// in — the recipient may be an accountant with no account — so the link
// itself is the credential: the archive id, the format and an expiry,
// signed with HMAC-SHA256 under a key derived from the server's JWT secret
// (both servers of a pair share it, so a link made by one works on the
// other). Nothing is stored: a link cannot be revoked before it expires,
// except by deleting the report.

// ErrBadLink is any link that is not valid now: tampered, expired, unknown.
var ErrBadLink = errors.New("this download link is not valid or has expired")

// LinkKey derives the signing key from the server secret.
func LinkKey(secret []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("openedge/report-download-link/v1"))
	return m.Sum(nil)
}

func linkPayload(archiveID int64, format string, exp time.Time) string {
	return fmt.Sprintf("%d.%s.%d", archiveID, format, exp.Unix())
}

// SignLink makes the token of a link to one archived file, valid until exp.
func SignLink(key []byte, archiveID int64, format string, exp time.Time) string {
	p := linkPayload(archiveID, format, exp)
	m := hmac.New(sha256.New, key)
	m.Write([]byte(p))
	return base64.RawURLEncoding.EncodeToString([]byte(p)) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// VerifyLink checks a token and gives what it grants.
func VerifyLink(key []byte, token string, now time.Time) (int64, string, time.Time, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || len(token) > 300 {
		return 0, "", time.Time{}, ErrBadLink
	}
	p, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	sig, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err1 != nil || err2 != nil {
		return 0, "", time.Time{}, ErrBadLink
	}
	m := hmac.New(sha256.New, key)
	m.Write(p)
	if !hmac.Equal(sig, m.Sum(nil)) {
		return 0, "", time.Time{}, ErrBadLink
	}
	f := strings.Split(string(p), ".")
	if len(f) != 3 {
		return 0, "", time.Time{}, ErrBadLink
	}
	id, err1 := strconv.ParseInt(f[0], 10, 64)
	expUnix, err2 := strconv.ParseInt(f[2], 10, 64)
	if err1 != nil || err2 != nil || (f[1] != "pdf" && f[1] != "xlsx") {
		return 0, "", time.Time{}, ErrBadLink
	}
	exp := time.Unix(expUnix, 0)
	if !now.Before(exp) {
		return 0, "", time.Time{}, ErrBadLink
	}
	return id, f[1], exp, nil
}
