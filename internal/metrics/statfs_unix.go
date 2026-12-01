//go:build linux || darwin

package metrics

import "syscall"

// FSStat returns the total, free and available bytes of the file system
// holding path (statfs). It runs inside the disk helper container
// (`boxship volume-helper statfs`, cmd/boxship).
func FSStat(path string) (total, free, avail uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, 0, err
	}
	bs := uint64(st.Bsize)
	return st.Blocks * bs, st.Bfree * bs, st.Bavail * bs, nil
}
