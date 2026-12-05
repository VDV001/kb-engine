package localfiles

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/daniil/kb-engine/internal/domain"
)

// ErrCopySourceUnavailable identifies a failure to read the selected source bytes.
var ErrCopySourceUnavailable = errors.New("copy source is unavailable")

// CopyDestination validates a planned file name under a currently open root.
func (s *Source) CopyDestination(rootPath, name string) (string, error) {
	root, err := s.copyRoot(rootPath, name)
	if err != nil {
		return "", err
	}
	if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			err = fs.ErrExist
		}
		return "", err
	}
	return filepath.Join(rootPath, name), nil
}

func (s *Source) copyRoot(rootPath, name string) (*os.Root, error) {
	if !portableName(name) {
		return nil, fs.ErrInvalid
	}
	i := slices.Index(s.roots, rootPath)
	if i < 0 {
		return nil, ErrNotAllowed
	}
	info, err := os.Stat(rootPath)
	if err != nil {
		return nil, err
	}
	root := s.dirs[i]
	opened, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, ErrNotAllowed
	}
	return root, nil
}

// CopyVerified publishes the same bytes the user chose and refuses overwrite.
func (s *Source) CopyVerified(ref domain.FileRef, destination string) error {
	data, err := s.ReadFileRef(ref)
	if err != nil {
		return errors.Join(ErrCopySourceUnavailable, err)
	}
	root, err := s.copyRoot(filepath.Dir(destination), filepath.Base(destination))
	if err != nil {
		return err
	}
	return PublishNew(root, filepath.Base(destination), 0o600, func(w io.Writer) error {
		_, err := io.Copy(w, bytes.NewReader(data))
		return err
	})
}

// AllowsActionHistory reports whether a recorded path still belongs to the
// current search scope, including a source file that has since been removed.
func (s *Source) AllowsActionHistory(path string) bool {
	_, rel, ok := s.locate(path)
	return ok && !s.throughSkipped(rel) && (s.indexable(filepath.Base(rel)) || versionable(filepath.Base(rel)))
}
