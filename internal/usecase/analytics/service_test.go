package analytics_test

import (
	"errors"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/analytics"
)

type fakeLoader struct {
	c   *domain.Catalog
	err error
}

func (f fakeLoader) Load() (*domain.Catalog, error) { return f.c, f.err }

func TestService(t *testing.T) {
	now := time.Date(2026, 6, 24, 0, 0, 0, 0, time.UTC)
	c, err := domain.NewCatalog([]domain.Entry{
		mkEntry(t, 1, "golang", at(2026, 6, 23)),
		mkEntry(t, 2, "frontend", at(2026, 6, 23)),
		mkEntry(t, 3, "golang", nil),
	})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	svc := analytics.NewServiceWithClock(fakeLoader{c: c}, func() time.Time { return now })

	overview, err := svc.Overview(4)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	growth := overview.Growth
	if len(growth) != 4 || growth[3].Count != 2 {
		t.Errorf("growth = %+v, want 4 weeks with latest count 2", growth)
	}

	cats := overview.Categories
	if len(cats) != 2 || cats[0].Category != "golang" || cats[0].Count != 2 {
		t.Errorf("categories = %+v, want golang/2 on top", cats)
	}
}

func TestService_LoadError(t *testing.T) {
	svc := analytics.NewService(fakeLoader{err: errors.New("boom")})
	if _, err := svc.Overview(4); err == nil {
		t.Error("Overview should propagate loader error")
	}
}
