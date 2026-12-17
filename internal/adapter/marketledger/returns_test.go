package marketledger

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestReturnReversesOriginalRevenueAndRestoresCost(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "returns.json"))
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
	verify(call("GET", "/api/return-options", ""), `"remaining":2`)
	verify(call("POST", "/api/movements", `{"kind":"return","date":"2026-12-08","product":"B","warehouse":"shared","channel":"Ozon","units":1,"originalSaleId":5,"restockDisposition":"sellable"}`), "ok")
	verify(call("GET", "/api/report", ""), `"profit":101000`)
	verify(call("GET", "/api/report", ""), `"returnedRevenue":120000`)
	verify(call("GET", "/api/report?from=2026-12-08&to=2026-12-08", ""), `"profit":-60000`)
}
