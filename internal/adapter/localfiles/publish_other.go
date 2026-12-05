//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly && !solaris && !aix && !windows

package localfiles

import (
	"errors"
	"io"
	"io/fs"
	"os"
)

func publishNew(*os.Root, string, fs.FileMode, func(io.Writer) error) error {
	return errors.ErrUnsupported
}
