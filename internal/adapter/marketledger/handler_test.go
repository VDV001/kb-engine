package marketledger

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDemoReportAndIdempotentImport(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 required for SQL report")
	}
	path := filepath.Join(t.TempDir(), "ledger.json")
	h := NewHandler(path)
	get := func(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		handler.ServeHTTP(rr, req)
		return rr
	}
	for range 2 {
		if rr := get(h, "POST", "/api/import", "{}"); rr.Code != 200 {
			t.Fatalf("import: %d %s", rr.Code, rr.Body)
		}
	}
	h = NewHandler(path)
	rr := get(h, "GET", "/api/report?from=2026-12-01&to=2026-12-07", "")
	var data struct {
		Groups []struct {
			Kind                  string
			Revenue, Cost, Profit int64
		}
		Stock []struct{ Value int64 }
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &data); rr.Code != 200 || err != nil {
		t.Fatalf("report: %d %s", rr.Code, rr.Body)
	}
	if len(data.Groups) == 0 || data.Groups[0].Kind != "total" || data.Groups[0].Revenue != 690000 || data.Groups[0].Cost != 400000 || data.Groups[0].Profit != 161000 || len(data.Stock) != 2 || data.Stock[0].Value+data.Stock[1].Value != 280000 {
		t.Fatalf("totals: %+v", data)
	}
	bad := get(h, "POST", "/api/movements", `{"kind":"sale","date":"2026-12-07","product":"A","channel":"Wildberries","units":2,"unitPrice":150000}`)
	if bad.Code != 422 {
		t.Fatalf("accepted negative stock: %d %s", bad.Code, bad.Body)
	}
	if again := get(h, "GET", "/api/report?to=2026-12-07", ""); !bytes.Contains(again.Body.Bytes(), []byte(`"profit":161000`)) {
		t.Fatalf("failed change modified report: %s", again.Body)
	}
}
