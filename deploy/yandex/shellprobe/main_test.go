package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/phonepage"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProbe(t *testing.T) {
	const version = "X-DVK-Shell-Version"
	h := phonepage.Handler()
	for _, tc := range []struct {
		name, path string
		mutate     func(*httptest.ResponseRecorder)
		transient  bool
	}{
		{"current", "", nil, false},
		{"missing worker", "/m/sw.js", func(w *httptest.ResponseRecorder) { w.Code = 404 }, false},
		{"mixed", "/m/app.js", func(w *httptest.ResponseRecorder) { w.Header().Set(version, "old") }, false},
		{"html as css", "/m/style.css", func(w *httptest.ResponseRecorder) { w.Body.Reset(); w.Body.WriteString("<html>") }, false},
		{"wrong MIME", "/m/style.css", func(w *httptest.ResponseRecorder) { w.Header().Set("Content-Type", "text/html") }, false},
		{"missing font", "/m/fonts/JetBrainsMono-Regular.woff2", func(w *httptest.ResponseRecorder) { w.Code = 404 }, false},
		{"old build", "/m/", nil, false},
		{"stale worker", "/m/sw.js", func(w *httptest.ResponseRecorder) { w.Body.WriteString("old") }, false},
		{"redirect", "/m/theme.js", func(w *httptest.ResponseRecorder) { w.Code = 302; w.Header().Set("Location", "/m/") }, false},
		{"rollout", "/m/app.js", func(w *httptest.ResponseRecorder) { w.Header().Del(version) }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hits := map[string]int{}
				rt := transport(func(r *http.Request) (*http.Response, error) {
					p := r.URL.Path
					if r.URL.Host != "fixture.invalid" || r.Method != "GET" || r.Header.Get("X-KB-Token")+r.Header.Get("Authorization")+r.Header.Get("Cookie") != "" || p == "/m/index.html" {
						t.Fatalf("unexpected request %s", r.URL)
					}
					hits[p]++
					w := httptest.NewRecorder()
					h.ServeHTTP(w, r)
					if tc.name == "old build" {
						old := strings.Repeat("a", 64)
						v := w.Header().Get(version)
						w.Header().Set(version, old)
						body := strings.ReplaceAll(w.Body.String(), v, old)
						body = strings.ReplaceAll(body, v[:12], old[:12])
						w.Body.Reset()
						w.Body.WriteString(body)
					} else if p == tc.path && (!tc.transient || hits[p] == 1) {
						tc.mutate(w)
					}
					res := w.Result()
					res.Header = w.Header().Clone()
					return res, nil
				})
				err := probe(t.Context(), rt, "https://fixture.invalid/")
				if tc.path == "" || tc.transient {
					if err != nil {
						t.Fatal(err)
					}
					want := 1
					if tc.transient {
						want = 2
					}
					if hits["/m/"] != want || hits["/m/app.js"] != want || hits["/m/fonts/OFL.txt"] != 1 || hits["/m/sw.js"] != 1 {
						t.Fatal(hits)
					}
				} else if err == nil || !strings.Contains(err.Error(), tc.path) || hits[tc.path] != 3 {
					t.Fatalf("hits=%v error=%v", hits, err)
				}
			})
		})
	}
}

func TestOverallTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		rt := transport(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		err := probe(t.Context(), rt, "https://fixture.invalid")
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "/m/") || time.Since(start) > 30*time.Second {
			t.Fatalf("elapsed=%s error=%v", time.Since(start), err)
		}
	})
}

func TestFontMediaType(t *testing.T) {
	for _, typ := range []string{"application/octet-stream", "font/woff2"} {
		if got := mediaType("/m/fonts/test.woff2", http.Header{"Content-Type": {typ}}); got != "font/woff2" {
			t.Errorf("%s: %s", typ, got)
		}
	}
}
