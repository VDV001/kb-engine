package analytics

import (
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// CatalogLoader is the port the analytics service depends on to obtain the
// catalog. The concrete implementation is wired by the caller (DIP).
type CatalogLoader interface {
	Load() (*domain.Catalog, error)
}

// Service computes analytics over a loaded catalog. It owns its clock so the
// delivery layer (HTTP handler) never reads the wall clock itself.
type Service struct {
	loader CatalogLoader
	now    func() time.Time
}

// NewService returns a Service backed by loader, using the real wall clock.
func NewService(loader CatalogLoader) *Service {
	return &Service{loader: loader, now: time.Now}
}

// NewServiceWithClock is NewService with an injectable clock, for deterministic
// tests.
func NewServiceWithClock(loader CatalogLoader, now func() time.Time) *Service {
	return &Service{loader: loader, now: now}
}

// Overview contains the dashboard totals from one catalog snapshot.
type Overview struct {
	Categories []CategorySize `json:"categories"`
	Growth     []WeekCount    `json:"growth"`
}

// Overview calculates weekly growth and category sizes from one catalog load.
func (s *Service) Overview(weeks int) (Overview, error) {
	c, err := s.loader.Load()
	if err != nil {
		return Overview{}, err
	}
	return Overview{
		Categories: CategorySizes(c),
		Growth:     GrowthByWeek(c, s.now(), weeks),
	}, nil
}

// Graph returns the tag-intersection knowledge graph, recomputed from the
// catalog on every call so new entries reshape it without a restart.
func (s *Service) Graph() (Graph, error) {
	c, err := s.loader.Load()
	if err != nil {
		return Graph{}, err
	}
	return TagGraph(c), nil
}
