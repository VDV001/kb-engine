package localfiles

import (
	"io/fs"
	"syscall"
	"time"
)

func fileCreationTime(info fs.FileInfo) time.Time {
	stat, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || stat.CreationTime == (syscall.Filetime{}) {
		return time.Time{}
	}
	return time.Unix(0, stat.CreationTime.Nanoseconds())
}
