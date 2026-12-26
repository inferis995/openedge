package backup

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	extPlain     = ".sql.gz"
	extEncrypted = ".sql.gz.age"
	extChecksum  = ".sha256"
	extPartial   = ".partial"
	stampLayout  = "20060102_150405"
)

// FileName is the name of a backup of db made at t.
func FileName(db string, t time.Time, encrypted bool) string {
	ext := extPlain
	if encrypted {
		ext = extEncrypted
	}
	return fmt.Sprintf("openedge_%s_%s%s", safeName(db), t.Format(stampLayout), ext)
}

// safeName keeps a database's name out of trouble in a file name.
func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, s)
}

// Files OpenEdge has written over time: the current name, scripts/backup.sh's
// earlier one (no database name) and the zips the application used to make.
var backupName = regexp.MustCompile(`^(openedge_(?:.+_)?(\d{8}_\d{6})\.sql\.gz(?:\.age)?|(?:full-backup|backup)-(\d{8}-\d{6})\.zip)$`)

// IsBackupName says whether a file of the backup folder is a backup: what is
// listed, offered for restore and, when old enough, deleted. Everything else
// in the folder is somebody else's and is left alone.
func IsBackupName(name string) bool { return backupName.MatchString(name) }

// isEncryptedName tells an encrypted backup by its name.
func isEncryptedName(name string) bool { return strings.HasSuffix(name, ".age") }

// ErrBadName is a file name that is not one of a backup.
var ErrBadName = errors.New("not the name of a backup")

// resolve is the path of the backup called name in dir. Names come from the
// API: only those of a backup are accepted, so none can leave the folder.
func resolve(dir, name string) (string, error) {
	if strings.Contains(name, "..") || name != filepath.Base(name) || !IsBackupName(name) {
		return "", ErrBadName
	}
	return filepath.Join(dir, name), nil
}

// writeChecksum writes the sidecar `sha256sum -c` reads.
func writeChecksum(path, sum string) error {
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+extChecksum+extPartial)
	if err := os.WriteFile(tmp, []byte(sum+"  "+filepath.Base(path)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path+extChecksum)
}

// readChecksum is the hash in the sidecar of a backup, empty without one.
func readChecksum(path string) string {
	b, err := os.ReadFile(path + extChecksum) // #nosec G304 -- a file of the backup directory, found by its name in the list
	if err != nil {
		return ""
	}
	f := strings.Fields(string(b))
	if len(f) == 0 || len(f[0]) != sha256.Size*2 {
		return ""
	}
	return strings.ToLower(f[0])
}

// ErrUnreadable is a file that is in the list, but not for core-api to read.
var ErrUnreadable = errors.New("core-api may not read this file")

// openFile opens a file of the backup directory, found by its name in the list,
// or one this server received. One that `docker compose cp` put there keeps the
// mode it had on the server, 0600, and belongs to root.
func openFile(path string) (*os.File, error) {
	f, err := os.Open(path) // #nosec G304 -- see above
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("%w (%w). One copied into the backup folder by hand must be given to its user, on the server: "+
			"docker compose exec -u root core-api chown openedge:openedge %s", ErrUnreadable, err, path)
	}
	return f, err
}

// Checksum is the SHA-256 of a file.
func Checksum(path string) (string, error) {
	f, err := openFile(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// format is what a file is, by its first bytes: a renamed file is still what
// it was.
type format int

const (
	formatUnknown format = iota
	formatGzip
	formatZip
	formatAge
	formatSQL
	formatCustom // pg_dump -Fc: nothing of OpenEdge has written one
)

func sniff(r *bufio.Reader) format {
	b, _ := r.Peek(64)
	switch {
	case bytes.HasPrefix(b, []byte{0x1f, 0x8b}):
		return formatGzip
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		return formatZip
	case bytes.HasPrefix(b, []byte("age-encryption.org/")):
		return formatAge
	case bytes.HasPrefix(b, []byte("PGDMP")):
		return formatCustom
	case bytes.HasPrefix(b, []byte("--\n-- PostgreSQL database dump")):
		return formatSQL
	}
	return formatUnknown
}

// HumanBytes writes a size the way an operator reads one.
func HumanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for rest := n / unit; rest >= unit && exp < 3; rest /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
