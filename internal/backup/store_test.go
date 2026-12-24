package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// "The last good backup is never deleted": a file with the name of a backup is
// not one until somebody has read it.
func TestTheLastGoodBackupStays(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	good := r.wait(r.e.Backup(KindManual, "")).Filename
	content, err := os.ReadFile(filepath.Join(r.e.Dir, good))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(r.e.Dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	yesterday := time.Now().AddDate(0, 0, -1)
	write("full-backup-20261220-030000.zip", []byte("PK\x03\x04 cut short"))
	cut := write(FileName("copied", yesterday, false), content[:len(content)/2])
	write(FileName("copied", yesterday, true), []byte("age-encryption.org/v1 and no checksum to compare it with"))
	if err := r.e.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.e.Delete(ctx, good); !errors.Is(err, ErrLastBackup) {
		t.Fatalf("deleting the only good backup: %v", err)
	}
	if err := r.e.Delete(ctx, cut); err != nil {
		t.Errorf("deleting a damaged one: %v", err)
	}

	// Each of these is enough to let the other go: one of scripts/backup.sh, an
	// encrypted one that is as it was written. And then the first, back in its
	// place, which this server has verified.
	plain, sealed := FileName("copied", yesterday, false), FileName("sealed", yesterday, true)
	for name, b := range map[string][]byte{plain: content, sealed: []byte("age-encryption.org/v1")} {
		path := filepath.Join(r.e.Dir, write(name, b))
		if name == sealed {
			sum, err := Checksum(path)
			if err == nil {
				err = writeChecksum(path, sum)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := r.e.Delete(ctx, good); err != nil {
			t.Errorf("deleting one with %s there: %v", name, err)
		}
		write(good, content)
		if err := r.e.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		if err := r.e.Delete(ctx, name); err != nil {
			t.Errorf("deleting %s: %v", name, err)
		}
	}
	// Back in its place, but not whole.
	r.exec(`UPDATE backup_catalog SET deleted_at = NOW()`)
	write(good, content[:len(content)/2])
	write(plain, content)
	if err := r.e.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.e.Delete(ctx, plain); !errors.Is(err, ErrLastBackup) {
		t.Errorf("deleting the only whole one: %v", err)
	}
}
