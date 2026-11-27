//go:build windows

package scanner

import (
	"os"

	"golang.org/x/sys/windows"
)

// statFileID returns the (volume serial, file index) identity of a file using
// GetFileInformationByHandle. It returns (0, 0) on any error.
func statFileID(absPath string, info os.FileInfo) (deviceID int64, inode int64) {
	p, err := windows.UTF16PtrFromString(absPath)
	if err != nil {
		return 0, 0
	}
	h, err := windows.CreateFile(
		p,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return 0, 0
	}
	defer windows.CloseHandle(h)

	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return 0, 0
	}
	return int64(fi.VolumeSerialNumber), int64(uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow))
}
