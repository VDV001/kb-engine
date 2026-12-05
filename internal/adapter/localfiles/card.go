package localfiles

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

// ErrFileChanged means the requested revision is no longer available.
var ErrFileChanged = errors.New("file changed; select it again")

// DescribeFile resolves a path under current roots and records the selected content.
// PDFs may be selected before text recognition finishes.
func (s *Source) DescribeFile(path string) (domain.FileCard, error) {
	f, root, canonical, err := s.openCard(path)
	if err != nil {
		return domain.FileCard{}, err
	}
	defer func() { _ = f.Close() }()
	data, info, err := readCard(f, canonical)
	if err != nil {
		return domain.FileCard{}, err
	}
	sum := sha256.Sum256(data)
	return domain.FileCard{
		Ref:  domain.FileRef{Path: canonical, Revision: hex.EncodeToString(sum[:])},
		Name: info.Name(), Source: root, Format: strings.ToLower(strings.TrimPrefix(filepath.Ext(canonical), ".")),
		Size: info.Size(), Modified: info.ModTime().UTC(), Index: "unknown",
	}, nil
}

// ReadFileRef returns only bytes whose digest matches the chosen revision. A
// caller writing a copy must use these bytes so a concurrent overwrite cannot
// change the copy after the verification.
func (s *Source) ReadFileRef(ref domain.FileRef) ([]byte, error) {
	f, _, path, err := s.openCard(ref.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return verifyCard(f, path, ref)
}

// OpenFileRef rechecks the selected file before passing its handle to a caller
// that only needs it for permission validation. For verified bytes use ReadFileRef.
func (s *Source) OpenFileRef(ref domain.FileRef) (*os.File, error) {
	f, _, path, err := s.openCard(ref.Path)
	if err != nil {
		return nil, err
	}
	_, err = verifyCard(f, path, ref)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func verifyCard(f *os.File, path string, ref domain.FileRef) ([]byte, error) {
	data, _, err := readCard(f, path)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	want, err := hex.DecodeString(ref.Revision)
	if err != nil || !bytes.Equal(want, hash[:]) {
		return nil, ErrFileChanged
	}
	return data, nil
}

func readCard(f *os.File, path string) ([]byte, os.FileInfo, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	limit := maxBytes(path)
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, nil, ErrNotAllowed
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return nil, nil, ErrFileChanged
	}
	return data, info, nil
}

func (s *Source) openCard(path string) (*os.File, string, string, error) {
	i, rel, ok := s.locate(path)
	name := filepath.Base(rel)
	if !ok || s.throughSkipped(rel) || (!s.indexable(name) && !versionable(name)) {
		return nil, "", "", ErrNotAllowed
	}
	f, err := openCardPath(s.dirs[i], rel)
	if err != nil {
		return nil, "", "", err
	}
	return f, s.roots[i], filepath.Join(s.roots[i], rel), nil
}

// FileRoot checks the file scope without reading the document contents.
func (s *Source) FileRoot(path string) (string, error) {
	f, root, _, err := s.openCard(path)
	if err != nil {
		return "", err
	}
	_ = f.Close()
	return root, nil
}

// openCardPath opens each component once and keeps the checked parent open
// until the child is opened. Reopening the whole path would resolve earlier
// components again after their checks.
func openCardPath(root *os.Root, rel string) (*os.File, error) {
	parts := strings.Split(rel, string(filepath.Separator))
	dir := root
	defer func() {
		if dir != root {
			_ = dir.Close()
		}
	}()
	for _, name := range parts[:len(parts)-1] {
		before, err := dir.Lstat(name)
		if err != nil || before.Mode().Type() != os.ModeDir {
			return nil, ErrNotAllowed
		}
		next, err := openCardDirectory(dir, name, before)
		if err != nil {
			return nil, err
		}
		if dir != root {
			_ = dir.Close()
		}
		dir = next
	}
	name := parts[len(parts)-1]
	before, err := dir.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, os.ErrNotExist
	case err != nil, !before.Mode().IsRegular(), before.Size() > maxBytes(rel):
		return nil, ErrNotAllowed
	}
	return openCardLeaf(dir, name, before)
}

func openCardLeaf(root *os.Root, name string, before os.FileInfo) (*os.File, error) {
	f, err := openCardData(root, name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, ErrFileChanged
	}
	return f, nil
}

func openCardDirectory(root *os.Root, name string, before os.FileInfo) (*os.Root, error) {
	next, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := next.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		_ = next.Close()
		return nil, ErrFileChanged
	}
	return next, nil
}
