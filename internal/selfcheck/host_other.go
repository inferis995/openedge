//go:build !linux

package selfcheck

import "time"

func diskSpace(string) (total, free, device uint64, ok bool) { return 0, 0, 0, false }

func clockError() (time.Duration, bool) { return 0, false }
