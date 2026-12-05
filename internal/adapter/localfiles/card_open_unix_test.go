//go:build unix

package localfiles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCardOpenRejectsReplacedFIFOWithoutWaitingForWriter(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	const name = "report.md"
	if err := root.WriteFile(name, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := root.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Rename(name, "report-old.md"); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(dir, name)
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := openCardLeaf(root, name, before)
		if err == nil {
			_ = f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrFileChanged) {
			t.Fatalf("opening substituted pipe: got %v, want ErrFileChanged", err)
		}
	case <-time.After(2 * time.Second):
		// Release a blocked reader even when this regression fails.
		if fd, err := unix.Open(pipe, unix.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
			_ = unix.Close(fd)
		}
		t.Fatal("opening the selected file blocked on a substituted FIFO")
	}
}
