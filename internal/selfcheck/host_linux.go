//go:build linux

package selfcheck

import (
	"time"

	"golang.org/x/sys/unix"
)

// diskSpace is the size and the free space of the disk path is on, and which
// disk it is.
func diskSpace(path string) (total, free, device uint64, ok bool) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return 0, 0, 0, false
	}
	if s.Type == unix.OVERLAYFS_SUPER_MAGIC && path == "/" {
		// The root of a container has the space of Docker's disk and a device
		// of its own; this file is mounted from that disk.
		path = "/etc/hostname"
	}
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return 0, 0, 0, false
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), st.Dev, true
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
