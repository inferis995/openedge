package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // what S3 calls Content-MD5
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 is as much of an S3 storage as a backup needs, in memory, with the
// bucket in the path. OPENEDGE_TEST_S3 (http://key:secret@host:port/bucket, an
// existing empty bucket) runs the same tests on a real one, which also checks
// the signatures.
type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string]object
	noDelete bool
	corrupt  bool  // loses the end of what it receives
	declares int64 // the size it says its objects have, when set
}

type object struct {
	body []byte
	meta http.Header
	at   time.Time
}

func s3Error(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><Error><Code>%s</Code><Message>%s</Message><BucketName>plant</BucketName></Error>`, code, code)
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(r.Header.Get("Authorization"), "Credential=oekey/") {
		s3Error(w, http.StatusForbidden, "InvalidAccessKeyId")
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket != "plant" {
		s3Error(w, http.StatusNotFound, "NoSuchBucket")
		return
	}
	o, there := f.objects[key]
	switch {
	case r.Method == http.MethodGet && key == "":
		type entry struct {
			Key          string
			Size         int
			LastModified time.Time
			ETag         string
		}
		var out struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []entry
		}
		for k, v := range f.objects {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				out.Contents = append(out.Contents, entry{k, len(v.body), v.at.UTC(), `"x"`})
			}
		}
		sort.Slice(out.Contents, func(i, j int) bool { return out.Contents[i].Key < out.Contents[j].Key })
		w.Header().Set("Content-Type", "application/xml")
		_ = xml.NewEncoder(w).Encode(out)
	case r.Method == http.MethodPut:
		body := payload(r)
		sum := md5.Sum(body) //nolint:gosec // as above
		if r.Header.Get("Content-MD5") != base64.StdEncoding.EncodeToString(sum[:]) {
			s3Error(w, http.StatusBadRequest, "BadDigest")
			return
		}
		if f.corrupt {
			body = body[:len(body)/2]
		}
		f.objects[key] = object{body, r.Header.Clone(), time.Now()}
		w.Header().Set("ETag", `"x"`)
	case !there:
		s3Error(w, http.StatusNotFound, "NoSuchKey")
	case r.Method == http.MethodDelete:
		if f.noDelete {
			s3Error(w, http.StatusForbidden, "AccessDenied")
			return
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default: // GET, HEAD
		for k, v := range o.meta {
			if strings.HasPrefix(k, "X-Amz-Meta-") {
				w.Header()[k] = v
			}
		}
		w.Header().Set("ETag", `"x"`)
		if f.declares > 0 {
			w.Header().Set("Last-Modified", o.at.UTC().Format(http.TimeFormat))
			w.Header().Set("Content-Length", strconv.FormatInt(f.declares, 10))
			_, _ = w.Write(o.body)
			return
		}
		http.ServeContent(w, r, "", o.at, bytes.NewReader(o.body))
	}
}

// payload is the body of a PUT, which over plain http comes in signed pieces:
// size;chunk-signature=…, the bytes, and again.
func payload(r *http.Request) []byte {
	if !strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
		b, _ := io.ReadAll(r.Body)
		return b
	}
	var out []byte
	in := bufio.NewReader(r.Body)
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return out
		}
		size, _, _ := strings.Cut(line, ";")
		n, err := strconv.ParseInt(size, 16, 32)
		if err != nil || n == 0 {
			return out
		}
		piece := make([]byte, n+2)
		if _, err := io.ReadFull(in, piece); err != nil {
			return out
		}
		out = append(out, piece[:n]...)
	}
}

// storage gives the settings of a storage to test with, and the fake when it
// is one.
func storage(t *testing.T) (S3Settings, *fakeS3) {
	t.Helper()
	s := S3Settings{Enabled: true, Bucket: "plant", Region: "us-east-1", Prefix: "site a/backups", AccessKey: "oekey", SecretKey: "oesecret123", Addressing: AddressingPath}
	real := os.Getenv("OPENEDGE_TEST_S3")
	var f *fakeS3
	if real != "" {
		u, err := url.Parse(real)
		if err != nil {
			t.Fatal(err)
		}
		s.Endpoint, s.Bucket, s.AccessKey = u.Scheme+"://"+u.Host, strings.Trim(u.Path, "/"), u.User.Username()
		s.SecretKey, _ = u.User.Password()
		s.Prefix = fmt.Sprintf("test %d", time.Now().UnixNano())
	} else {
		f = &fakeS3{objects: map[string]object{}}
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		s.Endpoint = srv.URL
	}
	t.Setenv("OPENEDGE_OUTBOUND_ALLOW", strings.TrimPrefix(s.Endpoint, "http://"))
	return s, f
}

//nolint:gocyclo // one scenario against a storage, step by step
func TestOffSiteStorage(t *testing.T) {
	s, _ := storage(t)
	ctx := context.Background()
	r, err := newRemote(&s)
	if err != nil {
		t.Fatal(err)
	}
	if refused, terr := r.test(ctx); terr != nil || refused {
		t.Fatalf("connection test: %v, delete refused: %v", terr, refused)
	}

	dir := t.TempDir()
	name := FileName("industrial_edge", time.Now(), false)
	path := filepath.Join(dir, name)
	content := bytes.Repeat([]byte("history "), 1<<16)
	if err = os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum, _ := Checksum(path)
	if _, err = r.upload(ctx, path, sum, nil); err != nil {
		t.Fatal(err)
	}
	files, err := r.list(ctx)
	if err != nil || len(files) != 1 || files[0].Name != name || files[0].SizeBytes != int64(len(content)) {
		t.Fatalf("list: %+v, %v", files, err)
	}
	back := filepath.Join(dir, "back")
	if err := r.download(ctx, name, back, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(back); !bytes.Equal(got, content) {
		t.Error("the file came back different")
	}

	// Retention: the newest is kept whatever its age, the others go, and
	// what is not a backup is not touched.
	time.Sleep(1100 * time.Millisecond) // the dates have the resolution of a second
	other := FileName("industrial_edge", time.Now().Add(time.Minute), false)
	if err := os.Rename(path, filepath.Join(dir, other)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.upload(ctx, filepath.Join(dir, other), sum, nil); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(100 * 24 * time.Hour)
	if n, err := r.prune(ctx, time.Now(), 30*24*time.Hour); n != 0 || err != nil {
		t.Errorf("pruned %d, %v", n, err)
	}
	if n, err := r.prune(ctx, later, 30*24*time.Hour); n != 1 || err != nil {
		t.Errorf("pruned %d, %v", n, err)
	}
	if n, err := r.prune(ctx, later, 30*24*time.Hour); n != 0 || err != nil {
		t.Errorf("the last copy was removed: %d, %v", n, err)
	}
	if files, _ = r.list(ctx); len(files) != 1 || files[0].Name != other {
		t.Errorf("left: %+v", files)
	}

	// What an administrator gets wrong is said in his words.
	for want, change := range map[string]func(*S3Settings){
		"does not exist":           func(s *S3Settings) { s.Bucket = "nowhere-to-be-found" },
		"access":                   func(s *S3Settings) { s.AccessKey = "somebody" },
		"bucket's name is missing": func(s *S3Settings) { s.Bucket = "" },
		"secret are missing":       func(s *S3Settings) { s.SecretKey = "" },
		"OPENEDGE_OUTBOUND_ALLOW":  func(s *S3Settings) { s.Endpoint = "http://127.0.0.1:9" },
	} {
		c := s
		change(&c)
		r, err := newRemote(&c)
		if err == nil {
			_, err = r.test(ctx)
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v", want, err)
		}
	}
}

func TestOffSiteStorageThatLosesData(t *testing.T) {
	if os.Getenv("OPENEDGE_TEST_S3") != "" {
		t.Skip("needs the fake storage")
	}
	s, f := storage(t)
	r, err := newRemote(&s)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), FileName("db", time.Now(), true))
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, _ := Checksum(path)
	f.corrupt = true
	if _, err := r.upload(context.Background(), path, sum, nil); err == nil || !strings.Contains(err.Error(), "5 bytes of 10") {
		t.Errorf("a truncated copy was taken for good: %v", err)
	}
	f.corrupt, f.noDelete = false, true
	if refused, err := r.test(context.Background()); err != nil || !refused {
		t.Errorf("a storage where nothing can be deleted: refused %v, %v", refused, err)
	}
	// Changed after the upload.
	if _, err := r.upload(context.Background(), path, sum, nil); err != nil {
		t.Fatal(err)
	}
	key := r.key(filepath.Base(path))
	o := f.objects[key]
	o.body = []byte("9876543210")
	f.objects[key] = o
	if err := r.download(context.Background(), filepath.Base(path), path+".back", nil); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("a changed copy was accepted: %v", err)
	}
}

// A copy that was made up for is uploaded after newer ones: the newest is the
// one its name says, for the list and for what is never deleted.
func TestOffSiteNewestIsByName(t *testing.T) {
	s, _ := storage(t)
	ctx := context.Background()
	r, err := newRemote(&s)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	newest, older := FileName("db", now, false), FileName("db", now.Add(-48*time.Hour), false)
	for _, name := range []string{newest, older} {
		path := filepath.Join(t.TempDir(), name)
		if err = os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		sum, _ := Checksum(path)
		if _, err = r.upload(ctx, path, sum, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond) // S3 dates have seconds
	}
	files, err := r.list(ctx)
	if err != nil || len(files) != 2 || files[0].Name != newest {
		t.Fatalf("%+v, %v", files, err)
	}
	if n, perr := r.prune(ctx, now.AddDate(1, 0, 0), 24*time.Hour); perr != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, perr)
	}
	if files, err = r.list(ctx); err != nil || len(files) != 1 || files[0].Name != newest {
		t.Errorf("left: %+v, %v", files, err)
	}
}

// The whole way: backup, copy, loss of the server's disk, restore from the
// storage; and a storage that is down, which does not cost the local backup.
func TestBackupOffSiteAndBack(t *testing.T) {
	r := newRig(t)
	s, _ := storage(t)
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	save := func(endpoint string) {
		kv, err := Normalize(map[string]string{KeyS3Enabled: "true", KeyS3Bucket: s.Bucket, KeyS3Endpoint: endpoint, KeyS3Region: s.Region,
			KeyS3Prefix: "/" + s.Prefix + "/", KeyS3AccessKey: s.AccessKey, KeyS3SecretKey: s.SecretKey, KeyS3Addressing: s.Addressing})
		if err == nil {
			err = SaveSettings(context.Background(), r.db, kv)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	save("http://127.0.0.1:9") // refused by the outbound policy
	first := r.wait(r.e.Backup(KindManual, ""))
	if first.Status != StatusWarning || !strings.Contains(first.Message, "S3") || first.Filename == "" {
		t.Fatalf("%+v", first)
	}
	if r.count(`SELECT count(*) FROM global_settings WHERE key = 'backup_s3_secret_key' AND value LIKE '%secret%'`) != 0 {
		t.Error("the secret is stored in clear")
	}
	save(s.Endpoint)
	time.Sleep(time.Second) // another name
	second := r.wait(r.e.Backup(KindManual, ""))
	if second.Status != StatusOK {
		t.Fatalf("%+v", second)
	}
	files, err := r.e.Remote(context.Background())
	if err != nil || len(files) != 2 {
		t.Fatalf("the copy that failed was not made up for: %+v, %v", files, err)
	}
	for _, f := range []string{first.Filename, second.Filename} {
		if err := os.Remove(filepath.Join(r.e.Dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	r.exec(`DELETE FROM alarm_definitions; DELETE FROM tags`)
	if j := r.wait(r.e.Restore(Source{Remote: second.Filename}, "", "")); j.Status != StatusOK {
		t.Fatalf("%+v", j)
	}
	if n := r.count(`SELECT count(*) FROM tags`); n != 50 {
		t.Errorf("%d tags", n)
	}
	left, _ := filepath.Glob(filepath.Join(r.e.Dir, ".*"+extPartial))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// The folder is usually on the disk of the database, which stops when it is
// full: a copy that does not fit is not even begun.
func TestRemoteCopyThatDoesNotFit(t *testing.T) {
	s, fake := storage(t)
	if fake == nil {
		t.Skip("not on a real storage")
	}
	const name = "openedge_x_20260101_000000.sql.gz"
	r, err := newRemote(&s)
	if err != nil {
		t.Fatal(err)
	}
	fake.objects[r.key(name)] = object{body: []byte("the first bytes"), at: time.Now()}
	fake.declares = 1 << 60
	dst := filepath.Join(t.TempDir(), "copy")
	if err := r.download(context.Background(), name, dst, func(int) {}); !errors.Is(err, ErrNoSpace) {
		t.Errorf("a copy of 1 EB: %v", err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Error("it was begun")
	}
}

// The secret must survive any number of starts, whatever its length, and one
// an earlier release left in clear is encrypted at the first.
func TestStoredSecret(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	const key = "0123456789abcdef0123456789abcdef"
	for _, secret := range []string{"short", "a-secret-of-20-bytes", strings.Repeat("wJalrXUt", 5), strings.Repeat("x", 90)} {
		for _, clear := range []bool{false, true} {
			t.Setenv("ENCRYPTION_KEY", key)
			stored := secret
			if !clear {
				kv, err := Normalize(map[string]string{KeyS3SecretKey: secret})
				if err != nil {
					t.Fatal(err)
				}
				stored = kv[KeyS3SecretKey]
			}
			if err := SaveSettings(ctx, r.db, map[string]string{KeyS3SecretKey: stored}); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ENCRYPTION_KEY", "another-key-of-32-bytes-in-total")
			if !clear {
				// A start with the wrong key must not spoil what the right one opens.
				ProtectStoredSecret(ctx, r.db)
			}
			t.Setenv("ENCRYPTION_KEY", key)
			for i := 0; i < 3; i++ {
				ProtectStoredSecret(ctx, r.db)
			}
			if s, err := LoadSettings(ctx, r.db); err != nil || s.S3.SecretKey != secret {
				t.Errorf("%q (in clear: %v) reads %q after three starts (%v)", secret, clear, s.S3.SecretKey, err)
			}
			if n := r.count(`SELECT count(*) FROM global_settings WHERE key = 'backup_s3_secret_key' AND position('` + secret + `' IN value) > 0`); n != 0 {
				t.Errorf("%q is stored in clear", secret)
			}
		}
	}
	t.Setenv("ENCRYPTION_KEY", "ANOTHER-KEY-OF-32-BYTES-IN-TOTAL")
	s, err := LoadSettings(ctx, r.db)
	if err != nil {
		t.Fatal(err)
	}
	s.S3.Bucket, s.S3.AccessKey = "b", "k"
	if _, err := newRemote(&s.S3); err == nil || !strings.Contains(err.Error(), "ENCRYPTION_KEY") {
		t.Errorf("with another key: %v", err)
	}
}
