//go:build !darwin && !windows

package localfiles

import (
	"io/fs"
	"time"
)

// ponytail: systems with no birth time in FileInfo omit it. Add a filesystem-
// specific lookup when a supported platform can supply it via the open root.
func fileCreationTime(fs.FileInfo) time.Time { return time.Time{} }
