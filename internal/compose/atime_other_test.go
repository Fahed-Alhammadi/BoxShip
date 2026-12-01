//go:build !linux && !darwin

package compose

import (
	"os"
	"time"
)

func accessTime(os.FileInfo) time.Time { return time.Time{} }
