package localfiles_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
)

func TestPublishNewNeverExposesPartialFiles(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	writeError := errors.New("failed to write the remaining bytes")
	err = localfiles.PublishNew(root, "note.md", 0o600, func(w io.Writer) error {
		if _, err := io.WriteString(w, "partial"); err != nil {
			return err
		}
		if _, err := root.Stat("note.md"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("final name visible before publication: %v", err)
		}
		return writeError
	})
	if !errors.Is(err, writeError) {
		t.Fatalf("write error: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed write left entries %v, err=%v", entries, err)
	}

	var created atomic.Int32
	var writers sync.WaitGroup
	for range 4 {
		writers.Go(func() {
			err := localfiles.PublishNew(root, "note.md", 0o600, func(w io.Writer) error {
				_, err := io.WriteString(w, "complete")
				return err
			})
			switch {
			case err == nil:
				created.Add(1)
			case !errors.Is(err, fs.ErrExist):
				t.Errorf("concurrent publication: %v", err)
			}
		})
	}
	writers.Wait()
	data, err := root.ReadFile("note.md")
	if created.Load() != 1 || err != nil || string(data) != "complete" {
		t.Fatalf("created=%d, note=%q, err=%v", created.Load(), data, err)
	}
}

func TestPublishNewRejectsUnsafeNamesAndExistingLinks(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	outside := filepath.Join(t.TempDir(), "outside.md")
	for _, name := range []string{"../outside.md", "sub/note.md", "sub\\note.md", "NUL.txt", "COM¹.md", "name:stream.md", "name.", "name\x00.md"} {
		if err := localfiles.PublishNew(root, name, 0o600, func(io.Writer) error { return nil }); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("invalid name %q: %v", name, err)
		}
	}
	if err := root.Symlink(outside, "note.md"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := localfiles.PublishNew(root, "note.md", 0o600, func(io.Writer) error { return nil }); !errors.Is(err, fs.ErrExist) {
		t.Errorf("existing symlink: %v", err)
	}
	if _, err := os.Stat(outside); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("outside path touched: %v", err)
	}
}

func TestPublishNewKeepsWrittenBytesWhenStagingNameIsReplaced(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	const want = "verified bytes"
	err = localfiles.PublishNew(root, "note.md", 0o600, func(w io.Writer) error {
		if _, err := io.WriteString(w, want); err != nil {
			return err
		}
		children, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(children) != 1 {
			t.Fatalf("expected one staging entry, got %v", children)
		}
		old := children[0]
		path := filepath.Join(dir, old.Name())
		if err := os.Rename(path, path+"-relocated"); err != nil {
			// Windows keeps its publication handle open without delete sharing.
			const windowsSharingViolation = syscall.Errno(32)
			if runtime.GOOS == "windows" && (errors.Is(err, fs.ErrPermission) || errors.Is(err, windowsSharingViolation)) {
				return nil
			}
			return err
		}
		if old.IsDir() {
			if err := os.Mkdir(path, 0o700); err != nil {
				return err
			}
			path = filepath.Join(path, filepath.Base(w.(*os.File).Name()))
		}
		return os.WriteFile(path, []byte("different bytes"), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := root.ReadFile("note.md")
	if err != nil || string(got) != want {
		t.Fatalf("published bytes = %q, %v; want %q", got, err, want)
	}
}
