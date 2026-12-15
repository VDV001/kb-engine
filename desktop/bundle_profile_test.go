package main

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	root "github.com/daniil/kb-engine"
	"github.com/daniil/kb-engine/internal/adapter/httpapi"
)

// Run against the actual files embedded by go:embed after copying the build
// into app-ui, as in just desktop. No server, Wails profile or network needed.
func TestBundledNowAssets(t *testing.T) {
	if os.Getenv("KB_TEST_BUNDLE") != "1" {
		t.Skip("run scripts/gates/bundle-profile.sh after building the frontend")
	}
	for range 2 {
		web, err := root.Frontend()
		if err != nil {
			t.Fatal(err)
		}
		ui, err := fs.Sub(appAssets, "app-ui")
		if err != nil {
			t.Fatal(err)
		}
		srv := httpapi.NewServer(nil, nil, nil, nil, nil, nil, httpapi.Documents{}, httpapi.EngineInfo{}, web)
		scripts, err := fs.Glob(web, "assets/*.js")
		if err != nil || len(scripts) < 2 {
			t.Fatalf("missing split scripts: %v %v", scripts, err)
		}
		for _, path := range append(scripts, "index.html") {
			want, err := fs.ReadFile(web, path)
			if err != nil {
				t.Fatal(err)
			}
			url := path
			typ := "javascript"
			if path == "index.html" {
				url = "?tab=now"
				typ = "text/html"
			}
			for _, prefix := range []string{"/", "/app/"} {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, prefix+url, nil)
				w := httptest.NewRecorder()
				if prefix == "/" {
					srv.ServeHTTP(w, r)
				} else {
					serveAppUI(w, r, builtAppUI(ui))
				}
				if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), typ) || !bytes.Equal(w.Body.Bytes(), want) {
					t.Fatalf("%s%s: status %d, type %s, size %d want %d", prefix, url, w.Code, w.Header().Get("Content-Type"), w.Body.Len(), len(want))
				}
			}
		}
	}
}
