package phonepage

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

// Two real shells share an origin. Only the mailbox and the choice of revision
// are synthetic. The browser installs the embedded sw.js without interception.
func browserShell(t *testing.T, mutate bool) http.Handler {
	t.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(static, "static", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := static.ReadFile(path)
		if err != nil {
			return err
		}
		files[path[len("static/"):]] = &fstest.MapFile{Data: data}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	files["app.js"].Data = append(files["app.js"].Data, []byte("\n// Second browser fixture revision\n")...)
	if mutate {
		// Negative control: only the test copy of B accepts stale dependencies.
		sw := files["sw.js"]
		guard := []byte(`res.headers.get("X-DVK-Shell-Version") !== shellVersion`)
		if !bytes.Contains(sw.Data, guard) {
			t.Fatal("worker version guard changed")
		}
		sw.Data = bytes.Replace(sw.Data, guard, []byte("false"), 1)
	}
	a, b := Handler(), shellHandler(files)
	var revision atomic.Value
	revision.Store("a")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /revision/{id}", func(w http.ResponseWriter, r *http.Request) {
		revision.Store(r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /control", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, "<!doctype html><title>Outside the worker scope</title>")
	})
	mux.HandleFunc("GET /m/", func(w http.ResponseWriter, r *http.Request) {
		switch revision.Load() {
		case "a":
			a.ServeHTTP(w, r)
		case "broken":
			if r.URL.Path == "/m/app.js" {
				a.ServeHTTP(w, r)
				return
			}
			b.ServeHTTP(w, r)
		case "b":
			b.ServeHTTP(w, r)
		default:
			http.Error(w, "offline", http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("HEAD /api/mail", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /api/mail", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"first":0,"more":false,"messages":[]}`)
	})
	mux.HandleFunc("POST /api/mail/{chat}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"seq":1}`)
	})
	return mux
}

func TestBrowserShellFixture(t *testing.T) {
	h := browserShell(t, false)
	get := func(path string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		v := w.Header().Get(shellVersionHeader)
		if w.Code != 200 || len(v) != 64 {
			t.Fatalf("%s: status %d, build %q", path, w.Code, v)
		}
		return v
	}
	a := get("/m/")
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/revision/broken", nil))
	b := get("/m/sw.js")
	if a == b || get("/m/app.js") != a {
		t.Fatal("expected mixed builds")
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/revision/b", nil))
	if get("/m/") != b || get("/m/app.js") != b {
		t.Fatal("expected repaired build")
	}
}

func TestHomeChromium(t *testing.T) {
	if os.Getenv("DVK_HOME_E2E") != "1" {
		t.Skip("set DVK_HOME_E2E=1 to run the Chromium integration")
	}
	server := httptest.NewServer(browserShell(t, os.Getenv("DVK_HOME_MUTATE") == "1"))
	defer server.Close()
	cmd := exec.CommandContext(t.Context(), "node", "../../../frontend/e2e/dvk-home-worker.cjs", server.URL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
