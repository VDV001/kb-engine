package localfiles_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
)

func TestCloseSourceWhileReadingFileCard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "card.md")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := localfiles.New([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = src.Close() })
	if _, err := src.DescribeFile(path); err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	var active sync.WaitGroup
	active.Go(func() {
		<-release
		for range 64 {
			_, _ = src.DescribeFile(path)
		}
	})
	active.Go(func() {
		<-release
		_ = src.Close()
	})
	close(release)
	active.Wait()
	if _, err := src.DescribeFile(path); err == nil {
		t.Fatal("closed source was still usable")
	}
}
