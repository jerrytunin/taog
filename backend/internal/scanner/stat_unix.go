//go:build !windows

package scanner

import (
	"os"
	"syscall"
)

// statFileID returns the (device, inode) identity of a file. It returns (0, 0)
// when the platform does not expose it.
func statFileID(absPath string, info os.FileInfo) (deviceID int64, inode int64) {
	if info == nil {
		var err error
		if info, err = os.Lstat(absPath); err != nil {
			return 0, 0
		}
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0
	}
	return int64(st.Dev), int64(st.Ino)
}
