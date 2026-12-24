package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// The off-site copy goes to any storage that speaks S3: AWS, MinIO,
// Cloudflare R2, Backblaze B2, Wasabi. Only the oldest part of the protocol is
// used (Content-MD5 on every part, ListObjectsV2, HEAD): the newer trailing
// checksums are refused by some of them, and Content-MD5 is what a bucket with
// object lock asks for.

const metaSHA256 = "Sha256"

type remote struct {
	cl *minio.Client
	s  S3Settings
}

func newRemote(s *S3Settings) (*remote, error) {
	if s.Bucket == "" {
		return nil, errors.New("the bucket's name is missing")
	}
	if s.unreadable && s.SecretKey == "" {
		return nil, errors.New("the saved secret key cannot be read, ENCRYPTION_KEY in .env has changed: enter the secret key again")
	}
	if s.AccessKey == "" || s.SecretKey == "" {
		return nil, errors.New("the access key and its secret are missing")
	}
	host, secure := "s3."+s.Region+".amazonaws.com", true
	if s.Endpoint != "" {
		var err error
		if host, secure, err = parseEndpoint(s.Endpoint); err != nil {
			return nil, err
		}
	}
	lookup := minio.BucketLookupAuto
	switch s.Addressing {
	case AddressingPath:
		lookup = minio.BucketLookupPath
	case AddressingVirtualHost:
		lookup = minio.BucketLookupDNS
	}
	cl, err := minio.New(host, &minio.Options{
		Creds: credentials.NewStaticV4(s.AccessKey, s.SecretKey, ""), Secure: secure, Region: s.Region, BucketLookup: lookup,
		// The same rules as every other address an administrator types.
		Transport: netguard.Default.Transport(),
	})
	if err != nil {
		return nil, err
	}
	return &remote{cl: cl, s: *s}, nil
}

func (r *remote) key(name string) string { return path.Join(r.s.Prefix, name) }

// upload copies a backup and its checksum to the bucket and asks the storage
// what it has: the size of the whole, on top of the MD5 it checked for each
// part.
func (r *remote) upload(ctx context.Context, file, sum string, onPct func(int)) (string, error) {
	st, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	key := r.key(st.Name())
	opts := minio.PutObjectOptions{
		ContentType: "application/octet-stream", SendContentMd5: true, NumThreads: 2,
		UserMetadata: map[string]string{metaSHA256: sum},
	}
	if onPct != nil {
		opts.Progress = &meter{r: neverEnding{}, total: st.Size(), on: onPct}
	}
	if _, err = r.cl.FPutObject(ctx, r.s.Bucket, key, file, opts); err != nil {
		return "", explainS3(err)
	}
	got, err := r.cl.StatObject(ctx, r.s.Bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return "", explainS3(err)
	}
	if got.Size != st.Size() {
		return "", fmt.Errorf("the storage has %d bytes of %d", got.Size, st.Size())
	}
	line := []byte(sum + "  " + st.Name() + "\n")
	if _, err := r.cl.PutObject(ctx, r.s.Bucket, key+extChecksum, bytes.NewReader(line), int64(len(line)),
		minio.PutObjectOptions{ContentType: "text/plain", SendContentMd5: true}); err != nil {
		return "", explainS3(err)
	}
	return key, nil
}

// neverEnding is what minio reads to say how much it has sent: only the
// count matters.
type neverEnding struct{}

func (neverEnding) Read(p []byte) (int, error) { return len(p), nil }

// RemoteFile is a backup in the bucket.
type RemoteFile struct {
	Name       string    `json:"filename"`
	SizeBytes  int64     `json:"size_bytes"`
	ModifiedAt time.Time `json:"modified_at"`
	Encrypted  bool      `json:"encrypted"`
}

// madeAt is the date in the name: a copy may be uploaded days later.
func (f *RemoteFile) madeAt() time.Time {
	if t, err := nameTime(f.Name); err == nil {
		return t
	}
	return f.ModifiedAt
}

// list gives the backups under the prefix, the newest first. Only files with
// the name of a backup, and not those in deeper folders: the bucket may hold
// other things, another server's backups too under another prefix.
func (r *remote) list(ctx context.Context) ([]RemoteFile, error) {
	prefix := r.s.Prefix
	if prefix != "" {
		prefix += "/"
	}
	out := []RemoteFile{}
	for o := range r.cl.ListObjects(ctx, r.s.Bucket, minio.ListObjectsOptions{Prefix: prefix}) {
		if o.Err != nil {
			return nil, explainS3(o.Err)
		}
		name := strings.TrimPrefix(o.Key, prefix)
		if IsBackupName(name) {
			out = append(out, RemoteFile{Name: name, SizeBytes: o.Size, ModifiedAt: o.LastModified, Encrypted: isEncryptedName(name)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].madeAt().After(out[j].madeAt()) })
	return out, nil
}

// prune deletes the remote backups older than keep, never the newest one. A
// storage that does not let these credentials delete (append-only keys, object
// lock) is a good idea, not a fault: the error is for the record.
func (r *remote) prune(ctx context.Context, now time.Time, keep time.Duration) (int, error) {
	files, err := r.list(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for i, f := range files {
		if i == 0 || now.Sub(f.ModifiedAt) <= keep {
			continue
		}
		if err := r.cl.RemoveObject(ctx, r.s.Bucket, r.key(f.Name), minio.RemoveObjectOptions{}); err != nil {
			return n, explainS3(err)
		}
		_ = r.cl.RemoveObject(ctx, r.s.Bucket, r.key(f.Name)+extChecksum, minio.RemoveObjectOptions{})
		n++
	}
	return n, nil
}

// download fetches a backup into dst and checks it against the checksum it
// was uploaded with.
func (r *remote) download(ctx context.Context, name, dst string, onPct func(int)) error {
	o, err := r.cl.GetObject(ctx, r.s.Bucket, r.key(name), minio.GetObjectOptions{})
	if err != nil {
		return explainS3(err)
	}
	defer func() { _ = o.Close() }()
	st, err := o.Stat()
	if err != nil {
		return explainS3(err)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // #nosec G304 -- a name this server made
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), &meter{r: o, total: st.Size, on: onPct})
	if err != nil {
		return explainS3(err)
	}
	if n != st.Size {
		return fmt.Errorf("the storage sent %d bytes of %d", n, st.Size)
	}
	if want := st.UserMetadata[metaSHA256]; want != "" && !strings.EqualFold(want, hex.EncodeToString(h.Sum(nil))) {
		return errors.New("the file in the storage is not the one that was uploaded: its checksum differs")
	}
	return f.Close()
}

// test proves that the settings work by doing what a backup does: write a
// small object, read its size back, list, delete. deleteRefused is not a
// fault (see prune) and is said to the administrator.
func (r *remote) test(ctx context.Context) (deleteRefused bool, err error) {
	key := r.key(fmt.Sprintf("openedge-connection-test-%d.txt", time.Now().UnixNano()))
	body := []byte("OpenEdge backup: connection test\n")
	if _, err = r.cl.PutObject(ctx, r.s.Bucket, key, bytes.NewReader(body), int64(len(body)),
		minio.PutObjectOptions{ContentType: "text/plain", SendContentMd5: true}); err != nil {
		return false, explainS3(err)
	}
	st, err := r.cl.StatObject(ctx, r.s.Bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return false, explainS3(err)
	}
	if st.Size != int64(len(body)) {
		return false, fmt.Errorf("the storage has %d bytes of %d", st.Size, len(body))
	}
	if _, err := r.list(ctx); err != nil {
		return false, err
	}
	return r.cl.RemoveObject(ctx, r.s.Bucket, key, minio.RemoveObjectOptions{}) != nil, nil
}

// explainS3 says in plain words the refusals an administrator can do
// something about.
func explainS3(err error) error {
	if err == nil {
		return nil
	}
	if netguard.IsBlocked(err) {
		return fmt.Errorf("%w. An address of the private network is allowed with OPENEDGE_OUTBOUND_ALLOW in .env", err)
	}
	r := minio.ToErrorResponse(err)
	switch r.Code {
	case "NoSuchBucket":
		return fmt.Errorf("the bucket %q does not exist", r.BucketName)
	case "InvalidAccessKeyId":
		return errors.New("the storage does not know this access key")
	case "SignatureDoesNotMatch":
		return errors.New("the secret key is wrong")
	case "AccessDenied":
		return fmt.Errorf("the storage refuses the access: the key needs to write, read and list %q", r.BucketName)
	case "AuthorizationHeaderMalformed", "PermanentRedirect":
		return fmt.Errorf("the region is wrong: %s", r.Message)
	case "RequestTimeTooSkewed":
		return errors.New("the clock of this server is wrong by more than 15 minutes")
	case "EntityTooLarge", "QuotaExceeded", "XMinioStorageFull":
		return errors.New("the storage is full, or the file is over its limit")
	}
	if r.StatusCode == http.StatusForbidden {
		return errors.New("the storage refuses the access: check the access key, the secret key and their permissions")
	}
	return err
}

// catchUp is how far back a copy that failed is tried again.
const catchUp = 7 * 24 * time.Hour

// copyOffSite uploads the backup just made, and those of the last week that
// did not get through, then applies the retention on the storage. A deletion
// refused is only logged: see prune.
func (e *Engine) copyOffSite(ctx context.Context, s *Settings) error {
	r, err := newRemote(&s.S3)
	if err != nil {
		return err
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT filename, COALESCE(sha256, '') FROM backup_catalog
		WHERE deleted_at IS NULL AND s3_key IS NULL AND node = $1 AND created_at > $2 ORDER BY created_at DESC`, e.Node, e.now().Add(-catchUp))
	if err != nil {
		return err
	}
	type pending struct{ name, sum string }
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.name, &p.sum); err != nil {
			_ = rows.Close()
			return err
		}
		todo = append(todo, p)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range todo {
		path, err := e.Path(p.name)
		if err != nil {
			continue
		}
		if p.sum == "" {
			if p.sum, err = Checksum(path); err != nil {
				return err
			}
		}
		e.progress("offsite", 0)
		key, err := r.upload(ctx, path, p.sum, func(pct int) { e.progress("offsite", pct) })
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		log.Printf("[BACKUP] %s copied to s3://%s/%s", p.name, s.S3.Bucket, key)
		if _, err := e.DB.ExecContext(ctx, `UPDATE backup_catalog SET s3_key = $2, storage = 'local+s3' WHERE filename = $1`, p.name, key); err != nil {
			return err
		}
	}
	days := s.S3.RetentionDays
	if days == 0 {
		days = s.RetentionDays
	}
	if n, err := r.prune(ctx, e.now(), time.Duration(days)*24*time.Hour); err != nil {
		log.Printf("[BACKUP] removing the old copies from the S3 storage: %v", err)
	} else if n > 0 {
		log.Printf("[BACKUP] %d copies older than %d days removed from the S3 storage", n, days)
	}
	return nil
}

// Remote lists the backups in the S3 storage.
func (e *Engine) Remote(ctx context.Context) ([]RemoteFile, error) {
	s, err := LoadSettings(ctx, e.DB)
	if err != nil {
		return nil, err
	}
	r, err := newRemote(&s.S3)
	if err != nil {
		return nil, err
	}
	return r.list(ctx)
}

// TestS3 tries the storage with the settings of the page, before they are
// saved: what is missing (the secret, which the page never receives) is taken
// from the saved ones.
func (e *Engine) TestS3(ctx context.Context, unsaved map[string]string) (deleteRefused bool, err error) {
	s, err := LoadSettings(ctx, e.DB)
	if err != nil {
		return false, err
	}
	set := func(k string, to *string) {
		if v, ok := unsaved[k]; ok && (v != "" || k != KeyS3SecretKey) {
			*to = strings.TrimSpace(v)
		}
	}
	saved := s.S3
	set(KeyS3Bucket, &s.S3.Bucket)
	set(KeyS3Endpoint, &s.S3.Endpoint)
	set(KeyS3Region, &s.S3.Region)
	set(KeyS3Prefix, &s.S3.Prefix)
	set(KeyS3AccessKey, &s.S3.AccessKey)
	set(KeyS3SecretKey, &s.S3.SecretKey)
	set(KeyS3Addressing, &s.S3.Addressing)
	s.S3.Prefix = strings.Trim(s.S3.Prefix, "/")
	if s.S3.Region == "" {
		s.S3.Region = "us-east-1"
	}
	// The saved secret goes only to the address it was saved for.
	if unsaved[KeyS3SecretKey] == "" && s.S3.Endpoint != saved.Endpoint {
		return false, errors.New("the address of the storage is new: enter the secret key again")
	}
	r, err := newRemote(&s.S3)
	if err != nil {
		return false, err
	}
	return r.test(ctx)
}
