package marketledger

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopDemoKeepsManualJournalSeparate(t *testing.T) {
	folder := t.TempDir()
	h := NewDesktopDesk(filepath.Join(folder, "manual.json"), filepath.Join(folder, "demo.json")).Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == "POST" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	check := func(w *httptest.ResponseRecorder, needle string) {
		t.Helper()
		if w.Code != 200 || !strings.Contains(w.Body.String(), needle) {
			t.Fatalf("want 200 and %q, got %d %s", needle, w.Code, w.Body)
		}
	}
	check(call("POST", "/api/movements", `{"kind":"receipt","date":"2026-12-01","product":"Private","units":1,"unitPrice":20000}`), "ok")
	check(call("POST", "/api/import", "{}"), `"mode":"demo"`)
	check(call("GET", "/api/report?mode=demo", ""), `"profit":161000`)
	check(call("GET", "/api/report", ""), `"product":"Private"`)
	check(call("GET", "/api/report", ""), `"profit":0`)
}
