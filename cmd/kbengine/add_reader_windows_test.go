package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/adapter/filebackup"
)

func TestAddCatalogReaderReleasesHandle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	// Disk latency cannot release this handle. Only the writer sleeping
	// between failed renames advances the virtual clock.
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		closed := make(chan error, 1)
		changes := 0
		err = catalogjson.UpdateLocal(path, func(raw []byte) ([]byte, error) {
			changes++
			if string(raw) != "[]" {
				t.Fatalf("unexpected document: %s", raw)
			}
			time.AfterFunc(80*time.Millisecond, func() { closed <- reader.Close() })
			return []byte("[1]"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
			t.Fatalf("no retry after reader release: %v", elapsed)
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != "[1]" || changes != 1 {
			t.Fatalf("document=%s changes=%d err=%v", got, changes, err)
		}
		checkCatalogSnapshot(t, path)
	})
}

func checkCatalogSnapshot(t *testing.T, path string) {
	t.Helper()
	snapshots, err := filepath.Glob(filepath.Join(filepath.Dir(path), filebackup.DirName, "catalog.*.json"))
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("snapshots=%v err=%v", snapshots, err)
	}
	old, err := os.ReadFile(snapshots[0])
	if err != nil || string(old) != "[]" {
		t.Fatalf("snapshot=%s err=%v", old, err)
	}
}

func TestAddCatalogReaderKeepsHandle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	err = catalogjson.UpdateLocal(path, func([]byte) ([]byte, error) { return []byte("[1]"), nil })
	if e, ok := errors.AsType[*os.LinkError](err); !ok || e.Op != "rename" {
		t.Fatalf("expected blocked rename, got %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "[]" {
		t.Fatalf("original=%s err=%v", got, err)
	}
	checkCatalogSnapshot(t, path)
	if tmp, err := filepath.Glob(filepath.Join(dir, ".catalog-*.tmp")); err != nil || len(tmp) != 0 {
		t.Fatalf("temporary files=%v err=%v", tmp, err)
	}
}
