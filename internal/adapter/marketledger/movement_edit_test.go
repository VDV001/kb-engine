package marketledger

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestCorrectionReplaysAffectedSalesAndRecordsPreviousInput(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "manual.json"))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ok := func(w *httptest.ResponseRecorder, text string) {
		t.Helper()
		if w.Code != 200 || !strings.Contains(w.Body.String(), text) {
			t.Fatalf("want 200 + %q, got %d %s", text, w.Code, w.Body)
		}
	}
	ok(call("POST", "/api/movements", `{"kind":"receipt","date":"2026-12-01","product":"A","units":2,"unitPrice":10000}`), "ok")
	ok(call("POST", "/api/movements", `{"kind":"sale","date":"2026-12-02","product":"A","channel":"Ozon","units":2,"unitPrice":20000}`), "ok")
	edit := `{"input":{"kind":"receipt","date":"2026-12-01","product":"A","units":2,"unitPrice":11000},"revision":1,"reason":"Уточнили закупочную цену"}`
	ok(call("POST", "/api/movements/1", edit), "ok")
	ok(call("GET", "/api/report", ""), `"profit":18000`)
	ok(call("GET", "/api/movements/1", ""), `"unitPrice":11000`)
	ok(call("GET", "/api/corrections", ""), `"unitPrice":10000`)
	if got := call("POST", "/api/movements/1", edit); got.Code != 422 {
		t.Fatalf("accepted stale edit: %d %s", got.Code, got.Body)
	}
}
