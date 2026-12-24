//go:build linux

package selfcheck

import (
	"time"

	"golang.org/x/sys/unix"
)

// diskSpace is the size and the free space of the disk path is on.
func diskSpace(path string) (total, free uint64, ok bool) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return 0, 0, false
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), true
}

// clockError is the kernel's bound on the error of the clock. Reading it needs
// no privilege, and a container has the clock of its host.
func clockError() (time.Duration, bool) {
	var t unix.Timex
	if _, err := unix.Adjtimex(&t); err != nil {
		return 0, false
	}
	return time.Duration(t.Maxerror) * time.Microsecond, true
}
