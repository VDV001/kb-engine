package marketledger

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnallocatedChargeAffectsChannelButNotProduct(t *testing.T) {
	handler := NewHandler(filepath.Join(t.TempDir(), "charges.json"))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == "POST" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	check := func(w *httptest.ResponseRecorder, token string) {
		t.Helper()
		if w.Code != 200 || !strings.Contains(w.Body.String(), token) {
			t.Fatalf("want %q with 200: %d %s", token, w.Code, w.Body)
		}
	}
	check(call("POST", "/api/import", "{}"), "ok")
	check(call("POST", "/api/movements", `{"kind":"charge","date":"2026-12-07","channel":"Ozon","otherExpense":11000,"description":"Хранение без связи с товаром"}`), "ok")
	check(call("GET", "/api/report?channel=Ozon", ""), `"profit":130000`)
	check(call("GET", "/api/report?channel=Ozon", ""), `"unallocated":11000`)
	check(call("GET", "/api/report?product=A&channel=Ozon", ""), `"profit":65000`)
}
