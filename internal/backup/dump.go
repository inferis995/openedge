package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/klauspost/compress/gzip"
)

const (
	// minFree is never used up by a backup: the folder is usually on the same
	// disk as the database, and a PostgreSQL without space stops.
	minFree = 256 << 20
	// minDumpBytes: even an empty OpenEdge schema is many times larger.
	minDumpBytes = 4096
	// headroom is how many more backups must still fit before the operator is
	// told that the space is running out.
	headroom = 3
)

// made is a backup that was written and read back.
type made struct {
	Name      string
	Path      string
	Size      int64
	SHA256    string
	Encrypted bool
	Info      *Info
	DBBytes   int64
	// verify opens the file for as long as this process remembers it: the
	// restore test of an encrypted backup needs it (throwaway in
	// encryption.go).
	verify []age.Identity
}

// dump writes one backup: pg_dump, compressed and encrypted on the way to the
// disk — never the SQL in clear on it, never the whole of anything in memory —
// under a hidden name, then read back from the disk to its last byte, and only
// then given its name.
func (e *Engine) dump(ctx context.Context, s *Settings, progress func(phase string, pct int)) (*made, error) {
	if err := os.MkdirAll(e.Dir, 0o750); err != nil {
		return nil, fmt.Errorf("creating the backup folder: %w", err)
	}
	m := &made{Encrypted: s.AgeRecipient != ""}
	if err := e.DB.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&m.DBBytes); err != nil {
		return nil, fmt.Errorf("reading the size of the database: %w", err)
	}
	if err := e.roomForBackup(ctx, m.DBBytes); err != nil {
		return nil, err
	}

	var recipients []age.Recipient
	if m.Encrypted {
		var err error
		if recipients, err = parseRecipients(s.AgeRecipient); err != nil {
			return nil, fmt.Errorf("the encryption key: %w", err)
		}
		r, id, err := throwaway(recipients)
		if err != nil {
			return nil, err
		}
		recipients, m.verify = append(recipients, r), []age.Identity{id}
	}

	// Names go by the second: a small database makes two backups in one.
	for at := e.now().In(Location()); ; at = at.Add(time.Second) {
		m.Name = FileName(e.Conn.Database, at, m.Encrypted)
		m.Path = filepath.Join(e.Dir, m.Name)
		if _, err := os.Lstat(m.Path); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return nil, err
		}
	}
	tmp := filepath.Join(e.Dir, "."+m.Name+extPartial)
	defer func() { _ = os.Remove(tmp) }() // nothing to remove once it has its name

	progress("dump", 0)
	if err := e.write(ctx, tmp, recipients, m, func(raw int64) {
		// The dump of a database is roughly as large as the database: good
		// enough for a bar, which stops at 95 until the end is really there.
		progress("dump", int(min(raw*100/max(m.DBBytes, 1), 95)))
	}); err != nil {
		return nil, err
	}

	// What counts is what is on the disk, not what was sent to it.
	progress("verify", 0)
	h := sha256.New()
	info, err := inspect(tmp, m.verify, h, func(pct int) { progress("verify", pct) })
	if err != nil {
		return nil, fmt.Errorf("the backup just written cannot be read back: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != m.SHA256 {
		return nil, errors.New("the backup just written differs from what the disk gives back")
	}
	if info.RawBytes < minDumpBytes {
		return nil, fmt.Errorf("the dump is %d bytes: too small to be the database", info.RawBytes)
	}
	info.DatabaseBytes = m.DBBytes
	m.Info = info

	if err := os.Rename(tmp, m.Path); err != nil {
		return nil, fmt.Errorf("giving the backup its name: %w", err)
	}
	if err := writeChecksum(m.Path, m.SHA256); err != nil {
		log.Printf("[BACKUP] writing the checksum of %s: %v", m.Name, err)
	}
	syncDir(e.Dir)
	return m, nil
}

// write streams pg_dump into path.
func (e *Engine) write(ctx context.Context, path string, recipients []age.Recipient, m *made, onRaw func(int64)) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // #nosec G304 -- a name this server made
	if err != nil {
		return fmt.Errorf("creating the file: %w", err)
	}
	defer func() { _ = f.Close() }() // the close that matters is below
	guard := &guarded{f: f, dir: e.Dir, sum: sha256.New()}

	var out io.Writer = guard
	var enc io.WriteCloser
	if len(recipients) > 0 {
		if enc, err = age.Encrypt(guard, recipients...); err != nil {
			return fmt.Errorf("encrypting: %w", err)
		}
		out = enc
	}
	z := gzip.NewWriter(out)

	// No --create, no --clean: the file must be harmless wherever it is
	// replayed. No excluded tables either: the rows of a hypertable live in
	// the chunks of _timescaledb_internal, and leaving those out once made
	// backups that restored an empty historian. A table locked by a
	// maintenance command for ten minutes is a backup to try again later, not
	// one that waits, with its own locks, until morning.
	defer e.giveWay(ctx)()
	snapshot, release, err := e.snapshot(ctx)
	if err != nil {
		return err
	}
	defer release()
	cmd := e.Conn.command(ctx, e.Conn.Database, "pg_dump", "--format=plain", "--no-owner", "--no-privileges", "--lock-wait-timeout=600000", "--snapshot="+snapshot)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Env = append(cmd.Env, "PGAPPNAME="+dumpApp)
	var words lastWords
	cmd.Stderr = &words
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("pg_dump: %w", err)
	}
	raw := &counter{on: onRaw}
	_, cerr := io.CopyBuffer(io.MultiWriter(z, raw), stdout, make([]byte, 256<<10))
	if cerr != nil {
		cancel()
	}
	werr := cmd.Wait()
	if cerr != nil {
		return fmt.Errorf("writing the backup: %w", cerr)
	}
	if werr != nil {
		return fmt.Errorf("pg_dump: %s", words.reason(e.Conn.Password))
	}
	if err := z.Close(); err != nil {
		return fmt.Errorf("writing the backup: %w", err)
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			return fmt.Errorf("encrypting: %w", err)
		}
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("writing the backup: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing the backup: %w", err)
	}
	m.Size, m.SHA256 = guard.n, hex.EncodeToString(guard.sum.Sum(nil))
	return nil
}

type counter struct {
	n, last int64
	on      func(int64)
}

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	if c.n-c.last > 8<<20 {
		c.last = c.n
		c.on(c.n)
	}
	return len(p), nil
}

// guarded writes a file, computes its checksum on the way, and stops before
// the disk is full: an estimate made at the start can be wrong, and other
// things write to the same disk.
type guarded struct {
	f       *os.File
	dir     string
	sum     hash.Hash
	n       int64
	checked int64
}

func (g *guarded) Write(p []byte) (int, error) {
	if g.n-g.checked > 32<<20 || g.checked == 0 {
		g.checked = max(g.n, 1)
		if free, err := FreeBytes(g.dir); err == nil && free < minFree {
			return 0, fmt.Errorf("%w: %s has %s left", ErrNoSpace, g.dir, HumanBytes(free))
		}
	}
	n, err := g.f.Write(p)
	g.sum.Write(p[:n])
	g.n += int64(n)
	return n, err
}

// roomForBackup refuses to start a backup the disk cannot hold. Refusing is
// the only clear outcome: running out half way costs the time and the space.
func (e *Engine) roomForBackup(ctx context.Context, dbBytes int64) error {
	free, err := FreeBytes(e.Dir)
	if err != nil {
		// Unknown is not insufficient.
		log.Printf("[BACKUP] free space unknown for %s: %v", e.Dir, err)
		return nil
	}
	need := uint64(minFree)
	if last := e.lastSize(ctx); last > 0 {
		need += uint64(last) + uint64(last)/2
	} else {
		// The first one: between a tenth of the database (rows as they are)
		// and all of it (chunks already compressed).
		need += uint64(dbBytes) / 3
	}
	if free < need {
		return fmt.Errorf("%w: the backup folder %s has %s free and a backup needs about %s",
			ErrNoSpace, e.Dir, HumanBytes(free), HumanBytes(need))
	}
	return nil
}

func (e *Engine) lastSize(ctx context.Context) int64 {
	var n sql.NullInt64
	_ = e.DB.QueryRowContext(ctx, `SELECT size_bytes FROM backup_catalog WHERE node = $1
		ORDER BY created_at DESC LIMIT 1`, e.Node).Scan(&n)
	return n.Int64
}

// Room says whether the backup folder can take n more bytes.
func (e *Engine) Room(n int64) error { return roomIn(e.Dir, n) }

func roomIn(dir string, n int64) error {
	free, err := FreeBytes(dir)
	if err != nil {
		return nil //nolint:nilerr // unknown is not insufficient
	}
	if n+minFree <= int64(min(free, 1<<62)) {
		return nil
	}
	return fmt.Errorf("%w: the backup folder %s has %s free and the file needs %s",
		ErrNoSpace, dir, HumanBytes(free), HumanBytes(uint64(n+minFree)))
}

// Receive writes what comes from r, whose length may not be known, in a file
// of the backup folder, and stops before the disk is full. It gives back the
// checksum.
func Receive(path string, r io.Reader) (n int64, sum string, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // #nosec G304 -- a name this server made
	if err != nil {
		return 0, "", err
	}
	g := &guarded{f: f, dir: filepath.Dir(path), sum: sha256.New()}
	_, err = io.Copy(g, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return g.n, hex.EncodeToString(g.sum.Sum(nil)), err
}

// PartialPath is where a file being received is kept: hidden, never taken for
// a backup, and removed after a day if nobody finishes it.
func (e *Engine) PartialPath(id string) string {
	return filepath.Join(e.Dir, ".upload-"+id+extPartial)
}

// CleanPartials removes the files nobody finished.
func (e *Engine) CleanPartials() { e.removePartials(24 * time.Hour) }

// CheckFolder says whether backups can be written at all, by writing.
// Nothing else settles it: a folder can exist, be listable, and refuse every
// file.
func (e *Engine) CheckFolder() error {
	if err := os.MkdirAll(e.Dir, 0o750); err != nil {
		return err
	}
	return probeWritable(e.Dir)
}

func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".openedge-write-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	closeErr := f.Close()
	rmErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return rmErr
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil { // #nosec G304 -- the backup directory of the configuration
		_ = d.Sync()
		_ = d.Close()
	}
}

// removePartials deletes the unfinished files of a process that died. The
// caller holds the lock, and in HA the folder is this server's own.
func (e *Engine) removePartials(olderThan time.Duration) {
	entries, err := os.ReadDir(e.Dir)
	if err != nil {
		return
	}
	for _, d := range entries {
		if !strings.HasPrefix(d.Name(), ".") || !strings.HasSuffix(d.Name(), extPartial) {
			continue
		}
		if info, err := d.Info(); err == nil && time.Since(info.ModTime()) > olderThan {
			_ = os.Remove(filepath.Join(e.Dir, d.Name()))
		}
	}
}
