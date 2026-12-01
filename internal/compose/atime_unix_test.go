//go:build linux || darwin

package compose

import (
	"os"
	"syscall"
	"time"
)

// accessTime is a file's last access time (zero when unknown). File
// systems mounted with noatime/relatime may not update it; the test then
// relies on its other checks.
func accessTime(fi os.FileInfo) time.Time {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}
	}
	return atime(st)
}
