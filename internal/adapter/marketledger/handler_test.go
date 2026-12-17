package marketledger

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func TestDemoDoesNotMixWithManualLedger(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "manual.json"))
	post := func(path, body string) int {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := post("/api/movements", `{"kind":"receipt","date":"2026-12-01","product":"Only manual","units":1,"unitPrice":12300}`); got != 200 {
		t.Fatalf("manual status %d", got)
	}
	if got := post("/api/import", "{}"); got != 422 {
		t.Fatalf("demo mixed with manual ledger: %d", got)
	}
}

func TestReportExportFormatsAndFilter(t *testing.T) {
	handler := NewHandler(filepath.Join(t.TempDir(), "export-ledger.json"))
	req := httptest.NewRequest("POST", "/api/import", bytes.NewBufferString("{}"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("seed: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct{ format, magic string }{{"pdf", "%PDF"}, {"xlsx", "PK"}, {"docx", "PK"}, {"doc", "\xd0\xcf\x11\xe0"}} {
		t.Run(tc.format, func(t *testing.T) {
			switch tc.format {
			case "pdf":
				if runtime.GOOS == "windows" {
					if _, err := windowsProgram("msedge.exe", filepath.Join("Microsoft", "Edge", "Application", "msedge.exe")); err != nil {
						t.Skip("requires Microsoft Edge on Windows")
					}
				} else if _, err := exec.LookPath(pdfHelper()); err != nil {
					t.Skip("requires the DVK native PDF helper")
				}
			case "doc":
				if _, err := exec.LookPath("/usr/bin/textutil"); err != nil {
					t.Skip("legacy DOC test requires macOS textutil")
				}
			}

			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/export/"+tc.format+"?from=2026-12-06&to=2026-12-06&channel=Wildberries", nil))
			if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte(tc.magic)) {
				t.Fatalf("status %d or invalid signature: %.120s", w.Code, w.Body.Bytes())
			}
			if name := w.Header().Get("Content-Disposition"); !strings.Contains(name, "."+tc.format) {
				t.Fatalf("wrong file name %s", name)
			}
		})
	}
}
