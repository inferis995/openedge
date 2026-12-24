package backup

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"
	"github.com/klauspost/compress/gzip"
)

// ErrNotABackup is a file nothing in OpenEdge can have written.
var ErrNotABackup = errors.New("this file is not an OpenEdge backup")

// opened is a backup being read: Read gives the SQL.
type opened struct {
	io.Reader
	Encrypted bool
	closers   []io.Closer
}

func (o *opened) Close() error {
	var first error
	for i := len(o.closers) - 1; i >= 0; i-- {
		if err := o.closers[i].Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// openBackup opens a file of any format OpenEdge has written: .sql.gz (with
// or without age), the older in-app .zip, or the bare SQL. tee, when set, sees
// the bytes of the file itself (for its checksum).
func openBackup(path string, ids []age.Identity, tee io.Writer) (*opened, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of the backup directory, or one this server received
	if err != nil {
		return nil, err
	}
	o := &opened{closers: []io.Closer{f}}
	fail := func(err error) (*opened, error) {
		_ = o.Close()
		return nil, err
	}
	var raw io.Reader = f
	if tee != nil {
		raw = io.TeeReader(f, tee)
	}
	r := bufio.NewReaderSize(raw, 256<<10)
	kind := sniff(r)
	if kind == formatAge {
		o.Encrypted = true
		if len(ids) == 0 {
			return fail(ErrNeedsIdentity)
		}
		plain, derr := age.Decrypt(r, ids...)
		if derr != nil {
			var noMatch *age.NoIdentityMatchError
			if errors.As(derr, &noMatch) {
				return fail(ErrWrongIdentity)
			}
			return fail(fmt.Errorf("the encrypted file is damaged: %w", derr))
		}
		r = bufio.NewReaderSize(plain, 256<<10)
		kind = sniff(r)
	}
	switch kind {
	case formatGzip:
		z, gerr := gzip.NewReader(r)
		if gerr != nil {
			return fail(fmt.Errorf("the file is damaged: %w", gerr))
		}
		o.closers = append(o.closers, z)
		o.Reader = z
	case formatZip:
		if o.Encrypted {
			return fail(ErrNotABackup)
		}
		rc, zerr := openZip(f)
		if zerr != nil {
			return fail(zerr)
		}
		o.closers = append(o.closers, rc)
		o.Reader = rc
	case formatSQL:
		o.Reader = r
	case formatCustom:
		return fail(errors.New("this is a pg_dump custom-format file, which OpenEdge does not write: restore it with pg_restore"))
	default:
		return fail(ErrNotABackup)
	}
	return o, nil
}

// openZip opens the dump inside an archive the application wrote before the
// two formats became one.
func openZip(f *os.File) (io.ReadCloser, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return nil, fmt.Errorf("the archive is damaged: %w", err)
	}
	var found *zip.File
	for _, e := range z.File {
		if e.Name == "full_backup.sql" || (found == nil && strings.HasSuffix(e.Name, ".sql")) {
			found = e
		}
	}
	if found == nil {
		return nil, errors.New("the archive contains no .sql dump")
	}
	rc, err := found.Open()
	if err != nil {
		return nil, fmt.Errorf("the archive is damaged: %w", err)
	}
	return rc, nil
}
