// Package backup makes, checks, keeps, copies off site and restores the
// backups of the platform's database (docs/deploy/BACKUP.md).
//
// There is one kind of file: the plain SQL of pg_dump, gzipped, encrypted with
// age when a recipient is set (openedge_<db>_<date>.sql.gz[.age]) — the same
// file scripts/backup.sh writes and scripts/restore.sh reads. It is streamed
// from pg_dump to the disk, read back in full before it gets its final name,
// and restored into a new database that replaces the live one only after it
// proved to be good.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The global_settings keys of the backup, the only place it is configured.
const (
	KeyEnabled       = "backup_enabled"
	KeySchedule      = "backup_schedule"
	KeyRetention     = "backup_retention_days"
	KeyAgeRecipient  = "backup_age_recipient"
	KeyTest          = "backup_test_schedule"
	KeyS3Enabled     = "backup_s3_enabled"
	KeyS3Bucket      = "backup_s3_bucket"
	KeyS3Endpoint    = "backup_s3_endpoint"
	KeyS3Region      = "backup_s3_region"
	KeyS3Prefix      = "backup_s3_prefix"
	KeyS3AccessKey   = "backup_s3_access_key"
	KeyS3SecretKey   = "backup_s3_secret_key"
	KeyS3Addressing  = "backup_s3_addressing"
	KeyS3Retention   = "backup_s3_retention_days"
	DefaultSchedule  = "0 3 * * *"
	DefaultRetention = 30
)

// How often a backup is restored for real, to know that it can be.
const (
	TestOff     = "off"
	TestWeekly  = "weekly"
	TestMonthly = "monthly"
)

// How the bucket is named in the requests to the S3 storage.
const (
	AddressingAuto        = "auto"         // the host name on AWS, the path elsewhere
	AddressingPath        = "path"         // https://host/bucket/key (MinIO, most self-hosted)
	AddressingVirtualHost = "virtual-host" // https://bucket.host/key
)

// Settings is the backup's configuration.
type Settings struct {
	Enabled       bool
	Schedule      string // five-field cron, in Location()
	RetentionDays int
	AgeRecipient  string // age public keys, one per line
	Test          string // off | weekly | monthly
	S3            S3Settings

	// ChangedAt is when when-to-run was last saved: a schedule set at noon
	// for three in the morning was not missed last night.
	ChangedAt time.Time
}

// S3Settings is where the off-site copies go.
type S3Settings struct {
	Enabled       bool
	Bucket        string
	Endpoint      string // empty: AWS
	Region        string
	Prefix        string // folder inside the bucket, without slashes at its ends
	AccessKey     string
	SecretKey     string
	Addressing    string
	RetentionDays int // 0: as the local files

	unreadable bool // a secret is stored, and ENCRYPTION_KEY does not open it
}

// sealed marks an encrypted secret. Earlier releases stored it in clear, and
// the look of a value does not tell the two apart.
const sealed = "enc:"

func readSecret(v string) (plain string, unreadable bool) {
	enc, ok := strings.CutPrefix(v, sealed)
	if !ok {
		return v, false
	}
	// Decrypt gives back what it cannot decrypt.
	if plain, err := crypto.Decrypt(enc); err == nil && plain != enc {
		return plain, false
	}
	return "", true
}

// Location is the time zone the schedule is read in: TZ, UTC when it is not
// set. The compose files set TZ to the plant's zone.
func Location() *time.Location {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		if loc, err := time.LoadLocation(strings.TrimPrefix(tz, ":")); err == nil {
			return loc
		}
	}
	return time.UTC
}

// LoadSettings reads the settings. A value that cannot be read (there is a
// validation on save, not on the database) falls back to its default rather
// than turning the backup off.
//
//nolint:gocyclo // one case per setting
func LoadSettings(ctx context.Context, db *sql.DB) (Settings, error) {
	s := Settings{
		Enabled: true, Schedule: DefaultSchedule, RetentionDays: DefaultRetention, Test: TestMonthly,
		S3: S3Settings{Region: "us-east-1", Addressing: AddressingAuto},
	}
	rows, err := db.QueryContext(ctx, `SELECT key, value, COALESCE(LEAST(updated_at, NOW()), 'epoch') FROM global_settings WHERE key LIKE 'backup\_%'`)
	if err != nil {
		return s, fmt.Errorf("reading the backup settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		var at time.Time
		if err := rows.Scan(&k, &v, &at); err != nil {
			return s, err
		}
		v = strings.TrimSpace(v)
		if (k == KeyEnabled || k == KeySchedule) && at.After(s.ChangedAt) {
			s.ChangedAt = at
		}
		if v == "" {
			continue
		}
		switch k {
		case KeyEnabled:
			s.Enabled = v != "false"
		case KeySchedule:
			if _, err := reports.ParseCron(v); err != nil {
				log.Printf("[BACKUP] the saved schedule cannot be read, using %q: %v", DefaultSchedule, err)
				continue
			}
			s.Schedule = v
		case KeyRetention:
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				s.RetentionDays = n
			}
		case KeyAgeRecipient:
			s.AgeRecipient = v
		case KeyTest:
			s.Test = v
		case KeyS3Enabled:
			s.S3.Enabled = v == "true"
		case KeyS3Bucket:
			s.S3.Bucket = v
		case KeyS3Endpoint:
			s.S3.Endpoint = v
		case KeyS3Region:
			s.S3.Region = v
		case KeyS3Prefix:
			s.S3.Prefix = strings.Trim(v, "/")
		case KeyS3AccessKey:
			s.S3.AccessKey = v
		case KeyS3SecretKey:
			s.S3.SecretKey, s.S3.unreadable = readSecret(v)
		case KeyS3Addressing:
			s.S3.Addressing = v
		case KeyS3Retention:
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				s.S3.RetentionDays = n
			}
		}
	}
	return s, rows.Err()
}

// ErrInvalid is a setting that cannot be saved.
var ErrInvalid = errors.New("invalid backup setting")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Normalize checks the backup_* settings somebody is about to save and
// returns them as they are stored: trimmed, the S3 secret encrypted. An empty
// secret is dropped (the page never receives the stored one, so an empty
// field means "as it is"). Nothing is written when one of them is wrong.
//
//nolint:gocyclo // one rule per setting
func Normalize(in map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(in))
	for k, v := range in {
		v = strings.TrimSpace(v)
		switch k {
		case KeyEnabled, KeyS3Enabled:
			if v != "true" && v != "false" {
				return nil, invalid("%s must be true or false", k)
			}
		case KeySchedule:
			c, err := reports.ParseCron(v)
			if err != nil {
				return nil, invalid("%s: %v", k, err)
			}
			first := c.Next(time.Now(), time.UTC)
			if first.IsZero() {
				return nil, invalid("%s: %q never comes", k, v)
			}
			// A backup reads the whole database: one every minute would be a
			// plant that does nothing else.
			for i := 0; i < 24; i++ {
				next := c.Next(first, time.UTC)
				if next.Sub(first) < time.Hour {
					return nil, invalid("%s: at most one backup per hour", k)
				}
				first = next
			}
		case KeyRetention:
			if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 3650 {
				return nil, invalid("%s must be between 1 and 3650", k)
			}
		case KeyS3Retention:
			if v == "" {
				v = "0"
			}
			if n, err := strconv.Atoi(v); err != nil || n < 0 || n > 3650 {
				return nil, invalid("%s must be between 0 and 3650", k)
			}
		case KeyTest:
			if v != TestOff && v != TestWeekly && v != TestMonthly {
				return nil, invalid("%s must be off, weekly or monthly", k)
			}
		case KeyAgeRecipient:
			if v != "" {
				if _, err := parseRecipients(v); err != nil {
					return nil, invalid("%s: %v", k, err)
				}
			}
		case KeyS3Addressing:
			if v == "" {
				v = AddressingAuto
			}
			if v != AddressingAuto && v != AddressingPath && v != AddressingVirtualHost {
				return nil, invalid("%s must be auto, path or virtual-host", k)
			}
		case KeyS3Endpoint:
			if v != "" {
				if _, _, err := parseEndpoint(v); err != nil {
					return nil, invalid("%s: %v", k, err)
				}
			}
		case KeyS3Prefix:
			v = strings.Trim(v, "/")
		case KeyS3Bucket, KeyS3Region, KeyS3AccessKey:
		case KeyS3SecretKey:
			if v == "" {
				continue
			}
			enc, err := crypto.Encrypt(v)
			if err != nil {
				return nil, invalid("the S3 secret key cannot be saved: ENCRYPTION_KEY (32 characters) is not set in the server's .env")
			}
			v = sealed + enc
		default:
			return nil, invalid("unknown setting %q", k)
		}
		out[k] = v
	}
	if out[KeyS3Enabled] == "true" {
		if b, given := out[KeyS3Bucket]; given && b == "" {
			return nil, invalid("the off-site copy needs the bucket's name")
		}
	}
	return out, nil
}

// SaveSettings stores normalized settings together or not at all.
func SaveSettings(ctx context.Context, db *sql.DB, kv map[string]string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for k, v := range kv {
		// updated_at moves only with the value: the scheduler reads "since
		// when is the schedule this one" from it.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO global_settings (key, value, updated_at) VALUES ($1, $2, NOW())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
			WHERE global_settings.value IS DISTINCT FROM EXCLUDED.value`, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ProtectStoredSecret encrypts an S3 secret saved in clear by an earlier
// release.
func ProtectStoredSecret(ctx context.Context, db *sql.DB) {
	var v string
	if err := db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = $1`, KeyS3SecretKey).Scan(&v); err != nil ||
		v == "" || strings.HasPrefix(v, sealed) || !crypto.KeyConfigured() {
		return
	}
	enc, err := crypto.Encrypt(v)
	if err != nil {
		return
	}
	if _, err := db.ExecContext(ctx, `UPDATE global_settings SET value = $2 WHERE key = $1 AND value = $3`, KeyS3SecretKey, sealed+enc, v); err != nil {
		log.Printf("[BACKUP] encrypting the stored S3 secret: %v", err)
	}
}

// parseEndpoint reads the address of an S3 storage: a URL or a bare host
// (https then).
func parseEndpoint(s string) (host string, secure bool, err error) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false, fmt.Errorf("the address must start with http:// or https://")
	}
	if u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		return "", false, fmt.Errorf("the address must be https://host[:port], without a path (the bucket has its own field)")
	}
	return u.Host, u.Scheme == "https", nil
}
