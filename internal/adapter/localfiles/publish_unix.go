//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly || solaris || aix

package localfiles

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

const stagedFileName = "data"

func publishNew(root *os.Root, name string, mode fs.FileMode, write func(io.Writer) error) error {
	stageName := ".dvk-" + rand.Text() + ".tmp"
	if err := root.Mkdir(stageName, 0o700); err != nil {
		return err
	}
	identity, err := root.Lstat(stageName)
	if err != nil {
		return err
	}
	if !identity.IsDir() {
		return fs.ErrPermission
	}
	stage, err := root.OpenRoot(stageName)
	if err != nil {
		return err
	}
	defer func() { _ = stage.Close() }()
	dir, err := stage.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := checkPrivateStage(dir, identity); err != nil {
		return err
	}
	defer clearStage(root, stageName, identity)
	f, err := stage.OpenFile(stagedFileName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer func() { _ = stage.Remove(stagedFileName) }()
	if err := write(f); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	return linkStaged(root, dir, name)
}

func checkPrivateStage(dir *os.File, identity os.FileInfo) error {
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &stat); err != nil {
		return err
	}
	if !os.SameFile(info, identity) || info.Mode().Perm()&0o077 != 0 || int(stat.Uid) != os.Geteuid() {
		return fs.ErrPermission
	}
	return nil
}

func clearStage(root *os.Root, stageName string, identity os.FileInfo) {
	if atName, err := root.Lstat(stageName); err == nil && os.SameFile(atName, identity) {
		_ = root.Remove(stageName)
	}
}

func linkStaged(root *os.Root, stage *os.File, name string) error {
	dst, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()

	// The staging directory is accessible only to this user. Link from its
	// already opened handle, even if its name in the destination was replaced.
	// ponytail: a filesystem without hard links fails before publication. Add
	// native no-replace rename when support for such a filesystem is needed.
	if err := unix.Linkat(int(stage.Fd()), stagedFileName, int(dst.Fd()), name, 0); err != nil {
		return &os.LinkError{Op: "link", Old: stagedFileName, New: name, Err: err}
	}
	return nil
}
