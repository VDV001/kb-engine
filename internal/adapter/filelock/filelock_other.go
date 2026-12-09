//go:build !unix && !windows

package filelock

import "os"

// ponytail: on remaining GOOS targets, callers have no cross-process lock.
// Add the platform lock implementation here if another target is supported.
func lock(*os.File) error { return nil }

func unlock(*os.File) error { return nil }

func tryLock(*os.File) (bool, error) { return true, nil }
