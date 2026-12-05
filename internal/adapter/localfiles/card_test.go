package localfiles

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestDescribeFileAndRecheckSelectedRevision(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "report.md")
	if err := os.WriteFile(path, []byte("selected"), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := New([]string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	card, err := src.DescribeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if card.Source != root || card.Name != "report.md" || card.Format != "md" || card.Ref.Path != path {
		t.Fatalf("unexpected card: %+v", card)
	}
	file, err := src.OpenFileRef(card.Ref)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil || string(data) != "selected" {
		t.Fatalf("selected bytes: %q, %v", data, err)
	}
	mod, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replaced"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod.ModTime(), mod.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := src.OpenFileRef(card.Ref); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("same-sized replacement with unchanged mtime: %v", err)
	}
}

func TestDescribeFileRejectsExcludedAndExternalPaths(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	hidden := filepath.Join(root, "private")
	if err := os.Mkdir(hidden, 0o700); err != nil {
		t.Fatal(err)
	}
	src, err := New([]string{root}, []string{"private"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	for _, path := range []string{filepath.Join(hidden, "report.md"), filepath.Join(outside, "report.md"), filepath.Join(root, ".env")} {
		if err := os.WriteFile(path, []byte("ordinary fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := src.DescribeFile(path); !errors.Is(err, ErrNotAllowed) {
			t.Fatalf("unexpected error for excluded file: %v", err)
		}
	}
}

func TestCardOpenRejectsChangedEntry(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	t.Run("leaf", func(t *testing.T) {
		const name = "report.md"
		if err := root.WriteFile(name, []byte("original bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		before, err := root.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := root.Rename(name, "report-old.md"); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(name, []byte("other bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := openCardLeaf(root, name, before)
		if err == nil {
			_ = f.Close()
		}
		if !errors.Is(err, ErrFileChanged) {
			t.Fatalf("opening replaced file: got %v, want ErrFileChanged", err)
		}
	})

	t.Run("directory", func(t *testing.T) {
		const name = "nested"
		if err := root.Mkdir(name, 0o700); err != nil {
			t.Fatal(err)
		}
		before, err := root.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := root.Rename(name, "nested-old"); err != nil {
			t.Fatal(err)
		}
		if err := root.Mkdir(name, 0o700); err != nil {
			t.Fatal(err)
		}
		next, err := openCardDirectory(root, name, before)
		if err == nil {
			_ = next.Close()
		}
		if !errors.Is(err, ErrFileChanged) {
			t.Fatalf("opening replaced directory: got %v, want ErrFileChanged", err)
		}
	})
}
