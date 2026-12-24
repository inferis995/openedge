package backup

import (
	"errors"
	"fmt"
	"strings"

	"filippo.io/age"
)

// The server holds only the recipients (public keys). The identity that opens
// a backup is typed at restore time, lives in memory for that restore and is
// never written anywhere, logs included.

// parseRecipients reads the age public keys a backup is encrypted for: more
// than one when, say, the integrator and the customer each keep their own key.
func parseRecipients(s string) ([]age.Recipient, error) {
	keys := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' })
	if len(keys) == 0 {
		return nil, errors.New("no age public key")
	}
	for _, k := range keys {
		if strings.HasPrefix(strings.ToUpper(k), "AGE-SECRET-KEY") {
			return nil, errors.New("this is the private key: keep it off the server and enter the public one (age1…)")
		}
	}
	//nolint:staticcheck // both kinds of key: age-keygen still makes the classic one
	rs, err := age.ParseRecipients(strings.NewReader(strings.Join(keys, "\n")))
	if err != nil {
		return nil, errors.New("not an age public key (it starts with age1…, see age-keygen)")
	}
	return rs, nil
}

// parseIdentity reads the private key somebody typed to open a backup: the
// key itself or the whole file age-keygen wrote. The error never quotes it.
func parseIdentity(s string) ([]age.Identity, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	ids, err := age.ParseIdentities(strings.NewReader(s))
	if err != nil || len(ids) == 0 {
		return nil, ErrBadIdentity
	}
	return ids, nil
}

// Errors of an encrypted file.
var (
	ErrBadIdentity   = errors.New("this is not an age private key: it starts with AGE-SECRET-KEY-1")
	ErrNeedsIdentity = errors.New("the backup is encrypted: the age private key is needed to open it")
	ErrWrongIdentity = errors.New("this private key does not open the backup: it was encrypted for another key")
)

// throwaway makes a key pair used for one backup and then forgotten. The file
// is encrypted for the customer's recipients and for this one, so that the
// server can read back what it has just written (and the restore test restore
// it) without ever holding the customer's private key: the pair exists only in
// memory, until the backup and its test are over.
func throwaway(rs []age.Recipient) (age.Recipient, age.Identity, error) {
	for _, r := range rs {
		// Post-quantum recipients cannot be mixed with classic ones.
		if _, pq := r.(*age.HybridRecipient); pq {
			id, err := age.GenerateHybridIdentity()
			if err != nil {
				return nil, nil, err
			}
			to := id.Recipient()
			return to, id, nil
		}
	}
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // the kind of key the recipients have
	if err != nil {
		return nil, nil, fmt.Errorf("generating the verification key: %w", err)
	}
	to := id.Recipient()
	return to, id, nil
}
