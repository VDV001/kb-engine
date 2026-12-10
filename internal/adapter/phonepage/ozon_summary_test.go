package phonepage

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOzonSummaryLandingUsesTheExistingPhoneOrigin(t *testing.T) {
	handler := Handler()
	for _, asset := range []struct{ path, text string }{
		{"/m/ozon-summary.html", `src="ozon-summary.js"`},
		{"/m/ozon-summary.js", "dvk-ozon://attention/v1/"},
	} {
		t.Run(asset.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, asset.path, nil))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), asset.text) {
				t.Fatalf("landing asset: status %d, body %q", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Referrer-Policy") != "no-referrer" ||
				!strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
				t.Fatalf("unsafe public landing headers: %v", rec.Header())
			}
		})
	}
}
