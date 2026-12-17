package marketledger

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevisionImportIsIdempotentAndReportsGaps(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "sources.json"))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == "POST" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	verify := func(w *httptest.ResponseRecorder, s string) {
		t.Helper()
		if w.Code != 200 || !strings.Contains(w.Body.String(), s) {
			t.Fatalf("want 200 with %q: %d %s", s, w.Code, w.Body)
		}
	}
	verify(call("POST", "/api/import", "{}"), "ok")
	verify(call("GET", "/api/report", ""), `"profit":161000`)
	for range 2 {
		verify(call("POST", "/api/reconcile", `{"mode":"revision"}`), "ok")
	}
	verify(call("GET", "/api/report", ""), `"profit":168000`)
	verify(call("GET", "/api/sources", ""), `"previousRevision":1`)
	verify(call("POST", "/api/import", "{}"), "ok")
	verify(call("GET", "/api/report", ""), `"profit":168000`)
	verify(call("POST", "/api/reconcile", `{"mode":"gap"}`), "ok")
	verify(call("GET", "/api/report", ""), `"profit":168000`)
	verify(call("GET", "/api/report", ""), `"complete":false`)
	verify(call("GET", "/api/sources", ""), `"nextCursor":"1"`)
	verify(call("POST", "/api/reconcile", `{"mode":"revision"}`), "ok")
	verify(call("GET", "/api/report", ""), `"complete":true`)
}
