package marketledger

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilteredReportExportUsesExactStableSnapshot(t *testing.T) {
	desk := NewHandler(filepath.Join(t.TempDir(), "report.json"))
	perform := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		desk.ServeHTTP(w, r)
		return w
	}
	if w := perform("POST", "/api/import", "{}"); w.Code != 200 {
		t.Fatal(w.Body)
	}
	var view struct{ Revision string }
	q := "product=A&account=Ozon/demo-ozon"
	w := perform("GET", "/api/report?"+q, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"profit":65000`) {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.Revision == "" {
		t.Fatalf("revision: %v", err)
	}
	for range 10 {
		w = perform("GET", "/api/export/xlsx?"+q+"&revision="+view.Revision, "")
		if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
			t.Fatalf("export: %d %s", w.Code, w.Body)
		}
	}
	if w = perform("GET", "/api/export/xlsx?product=B&account=Ozon/demo-ozon&revision="+view.Revision, ""); w.Code != 422 {
		t.Fatalf("accepted an old snapshot: %d", w.Code)
	}
}
