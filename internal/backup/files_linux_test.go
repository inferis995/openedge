package backup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// A backup copied into the volume with `docker compose cp` belongs to root and
// has the mode it had on the server, 0600: who reads "permission denied" on a
// file that is in the list must be told what to do.
func TestFileCopiedInByRoot(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root, to make a file of root's")
	}
	dir := t.TempDir()
	for d := dir; d != os.TempDir() && d != "/"; d = filepath.Dir(d) {
		if err := os.Chmod(d, 0o755); err != nil { //nolint:gosec // a test folder
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "openedge_x_20260101_000000.sql.gz")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// This thread alone reads as somebody else; it ends with the goroutine.
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		if err := syscall.Setfsuid(1001); err != nil {
			t.Errorf("setfsuid: %v", err)
			return
		}
		_, inspected := Inspect(path, "")
		_, summed := Checksum(path)
		for _, err := range []error{inspected, summed} {
			if !errors.Is(err, ErrUnreadable) || !strings.Contains(err.Error(), "chown openedge:openedge "+path) {
				t.Errorf("a file of root's: %v", err)
			}
		}
	}()
	<-done
}
