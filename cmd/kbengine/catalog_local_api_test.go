//go:build unix || windows

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob/blobfs"
	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/adapter/userauth"
)

func TestLocalCatalogAPIUsesCLILock(t *testing.T) {
	dir := t.TempDir()
	handler, err := localFinanceHandler(t.Context(), dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, filepath.FromSlash(userauth.LocalFinanceCatalogKey()))
	assertCatalogAPIUsesCLILock(t, handler, path)
}

func TestLocalTenantCatalogAPIUsesCLILock(t *testing.T) {
	dir := t.TempDir()
	store, err := blobfs.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	const key = "users/example/kb/_data/catalog.json"
	if _, err := store.Put(t.Context(), key, []byte("{\"entries\":[]}"), ""); err != nil {
		t.Fatal(err)
	}
	src, err := storeCatalogSource(t.Context(), store, key, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := buildServeHandlerFrom(src, "", "", "", "", "", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertCatalogAPIUsesCLILock(t, handler, filepath.Join(dir, filepath.FromSlash(key)))
}

func assertCatalogAPIUsesCLILock(t *testing.T, handler http.Handler, path string) {
	t.Helper()
	result := make(chan *httptest.ResponseRecorder, 1)
	var early *httptest.ResponseRecorder
	err := catalogjson.UpdateLocal(path, func(raw []byte) ([]byte, error) {
		go func() {
			result <- do(handler, http.MethodPost, "/api/entries", `{"title":"API","category":"golang","url":"https://example.org/api"}`, "")
		}()
		select {
		case early = <-result:
			t.Errorf("API completed before CLI unlocked: %d %s", early.Code, early.Body)
		case <-time.After(250 * time.Millisecond):
		}
		return bytes.Replace(raw, []byte(`"entries":[]`), []byte(`"entries":[{"id":1,"title":"CLI","category":"golang","url":"https://example.org/cli","status":"keep"}]`), 1), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if early == nil {
		select {
		case early = <-result:
		case <-time.After(20 * time.Second):
			t.Fatal("API did not finish after CLI unlocked")
		}
	}
	if early.Code != http.StatusCreated {
		t.Fatalf("API: %d %s", early.Code, early.Body)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("https://example.org/api")) || !bytes.Contains(data, []byte("https://example.org/cli")) {
		t.Fatalf("one acknowledged update was lost: %s, %v", data, err)
	}
}
