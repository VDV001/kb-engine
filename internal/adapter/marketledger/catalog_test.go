package marketledger

import (
	"bytes"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogKeepsIdentityAndValidatesReassignment(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "catalog.json"))
	invoke := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	require := func(w *httptest.ResponseRecorder, status int, needle string) {
		t.Helper()
		if w.Code != status || !strings.Contains(w.Body.String(), needle) {
			t.Fatalf("want %d with %q; got %d %s", status, needle, w.Code, w.Body)
		}
	}
	require(invoke("POST", "/api/import", "{}"), 200, "ok")
	require(invoke("GET", "/api/catalog", ""), 200, "WB-791")
	require(invoke("POST", "/api/catalog/products", `{"id":"A","name":"Новый товар А","article":"INT-A"}`), 200, "INT-A")
	require(invoke("GET", "/api/catalog", ""), 200, "Новый товар А")
	offer := `{"platform":"Wildberries","account":"demo-wb","sku":"WB-791","product":"B","previous":"A"}`
	require(invoke("POST", "/api/catalog/preview", offer), 200, `"affected":1`)
	require(invoke("POST", "/api/catalog/bindings", offer), 200, "WB-791")
	// The same external SKU in another account stays an independent binding.
	require(invoke("POST", "/api/catalog/bindings", `{"platform":"Wildberries","account":"other","sku":"WB-791","product":"A"}`), 200, "other")
	require(invoke("GET", "/api/catalog", ""), 200, `"previous":"A"`)
	require(invoke("POST", "/api/catalog/bindings", offer), 422, "изменил")
	require(invoke("GET", "/api/report", ""), 200, `"revenue":690000`)
}
