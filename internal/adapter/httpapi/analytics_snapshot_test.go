package httpapi_test

import (
	"encoding/json/v2"
	"net/http"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/httpapi"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/analytics"
)

type changingAnalyticsCatalog struct {
	before *domain.Catalog
	after  *domain.Catalog
	loads  int
}

func (l *changingAnalyticsCatalog) Load() (*domain.Catalog, error) {
	l.loads++
	if l.loads == 1 {
		return l.before, nil
	}
	return l.after, nil
}

func TestServer_analyticsUsesOneCatalogSnapshot(t *testing.T) {
	entries, err := (fakeQuery{}).Entries()
	if err != nil {
		t.Fatal(err)
	}
	before, err := domain.NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	after, err := domain.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	loader := &changingAnalyticsCatalog{before: before, after: after}
	analyzer := analytics.NewServiceWithClock(loader, func() time.Time {
		return time.Date(2026, 4, 18, 0, 0, 0, 0, time.UTC)
	})
	server := httpapi.NewServer(fakeQuery{}, fakeAudit{}, analyzer, nil, nil, nil, httpapi.Documents{}, testEngine, nil)

	for _, tc := range []struct {
		name           string
		wantLoads      int
		wantGrowth     int
		wantCategories int
	}{
		{name: "before update", wantLoads: 1, wantGrowth: 1, wantCategories: 2},
		{name: "after update", wantLoads: 2, wantGrowth: 0, wantCategories: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, server, "/api/analytics")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			var body struct {
				Growth     []analytics.WeekCount    `json:"growth"`
				Categories []analytics.CategorySize `json:"categories"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Growth) == 0 || body.Growth[len(body.Growth)-1].Count != tc.wantGrowth {
				t.Errorf("growth = %v, want latest count %d", body.Growth, tc.wantGrowth)
			}
			if body.Categories == nil || len(body.Categories) != tc.wantCategories {
				t.Errorf("categories = %#v, want a list of length %d", body.Categories, tc.wantCategories)
			}
			if loader.loads != tc.wantLoads {
				t.Errorf("catalog loads = %d, want %d", loader.loads, tc.wantLoads)
			}
		})
	}
}
