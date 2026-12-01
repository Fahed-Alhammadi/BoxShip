//go:build !linux && !darwin

package metrics

import "errors"

// FSStat is not available on this system (the disk helper runs on Linux).
func FSStat(string) (total, free, avail uint64, err error) {
	return 0, 0, 0, errors.New("statfs is not supported on this system")
}
