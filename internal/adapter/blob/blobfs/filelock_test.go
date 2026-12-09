package blobfs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/blob/blobfs"
	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

func TestCatalogSidecarCannotAliasStoreLock(t *testing.T) {
	for _, tc := range []struct {
		name string
		link func(string, string) error
	}{{"symbolic", func(_, link string) error { return os.Symlink(blobfs.LockName, link) }}, {"hard", os.Link}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := blobfs.New(dir)
			if err != nil {
				t.Fatal(err)
			}
			const key = "catalog.json"
			if _, err := s.Put(t.Context(), key, []byte("{\"entries\":[]}"), ""); err != nil {
				t.Fatal(err)
			}
			if err := tc.link(filepath.Join(dir, blobfs.LockName), filepath.Join(dir, key+filelock.Suffix)); err != nil {
				t.Skipf("creating a %s link is not supported: %v", tc.name, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			called := false
			err = catalogjson.NewStoreWriter(s, key).Update(ctx, func(raw []byte) ([]byte, error) {
				called = true
				return raw, nil
			})
			if !errors.Is(err, blob.ErrInvalidKey) || called {
				t.Fatalf("aliased lock: called=%t err=%v", called, err)
			}
		})
	}
}
