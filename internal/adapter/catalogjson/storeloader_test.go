package catalogjson_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/blob/blobfs"
	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
)

const catalogKey = "users/u1/kb/_data/catalog.json"

func catalogOf(titles ...string) string {
	entries := make([]string, len(titles))
	for i, title := range titles {
		entries[i] = fmt.Sprintf(`{"id":%d,"habr_id":%d,"title":%q,"url":"https://h/","category":"golang","status":"read"}`, i+1, i+1, title)
	}
	return `{"entries":[` + strings.Join(entries, ",") + `]}`
}

// countingStore counts full reads: условный ответ «не изменился» полным
// чтением не считается.
type countingStore struct {
	blob.Store
	full atomic.Int64
}

func (c *countingStore) GetIfChanged(ctx context.Context, key, etag string) (blob.Object, error) {
	o, err := c.Store.GetIfChanged(ctx, key, etag)
	if err == nil {
		c.full.Add(1)
	}
	return o, err
}

func newCountingStore(t *testing.T) *countingStore {
	t.Helper()
	s, err := blobfs.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &countingStore{Store: s}
}

func TestStoreLoaderReadsOnceWhileUnchanged(t *testing.T) {
	s := newCountingStore(t)
	if _, err := s.Put(context.Background(), catalogKey, []byte(catalogOf("A", "B")), ""); err != nil {
		t.Fatal(err)
	}
	l := catalogjson.NewStoreLoader(context.Background(), s, catalogKey)
	first, err := l.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if first.Len() != 2 {
		t.Fatalf("Len = %d, want 2", first.Len())
	}
	for range 5 {
		again, err := l.Load()
		if err != nil {
			t.Fatal(err)
		}
		if again != first {
			t.Fatal("unchanged catalog was decoded again")
		}
	}
	if n := s.full.Load(); n != 1 {
		t.Fatalf("%d full reads of an unchanged catalog, want 1", n)
	}
}

func TestStoreLoaderSeesANewVersion(t *testing.T) {
	s := newCountingStore(t)
	etag, err := s.Put(context.Background(), catalogKey, []byte(catalogOf("A")), "")
	if err != nil {
		t.Fatal(err)
	}
	l := catalogjson.NewStoreLoader(context.Background(), s, catalogKey)
	if c, err := l.Load(); err != nil || c.Len() != 1 {
		t.Fatalf("first Load: %v", err)
	}
	if _, err := s.Put(context.Background(), catalogKey, []byte(catalogOf("A", "B", "C")), etag); err != nil {
		t.Fatal(err)
	}
	c, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Len() != 3 {
		t.Fatalf("after an update Len = %d, want 3", c.Len())
	}
}

func TestStoreLoaderMissingCatalogIsAnError(t *testing.T) {
	s := newCountingStore(t)
	l := catalogjson.NewStoreLoader(context.Background(), s, catalogKey)
	if _, err := l.Load(); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Load of a missing catalog: err = %v, want ErrNotFound", err)
	}
}

func TestStoreLoaderFailedFirstReadIsNotAStaleFallback(t *testing.T) {
	transient := errors.New("synthetic S3 503")
	store := &flakyStore{Store: newCountingStore(t)}
	store.err.Store(&transient)
	loader := catalogjson.NewStoreLoader(t.Context(), store, catalogKey)
	if got, err := loader.Load(); got != nil || !errors.Is(err, transient) {
		t.Fatalf("first read: catalog=%v err=%v", got, err)
	}
	if degraded, confirmed, staleReads := loader.Freshness(); degraded || !confirmed.IsZero() || staleReads != 0 {
		t.Fatalf("initial failure status: degraded=%t, confirmed=%v, staleReads=%d", degraded, confirmed, staleReads)
	}
}

// Битая новая версия — ошибка, а не тихий показ прежней: иначе правка,
// сломавшая каталог, выглядела бы как правка, которая не дошла.
func TestStoreLoaderBrokenNewVersionIsAnError(t *testing.T) {
	s := newCountingStore(t)
	etag, err := s.Put(context.Background(), catalogKey, []byte(catalogOf("A")), "")
	if err != nil {
		t.Fatal(err)
	}
	l := catalogjson.NewStoreLoader(context.Background(), s, catalogKey)
	if _, err := l.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(context.Background(), catalogKey, []byte(`{"entries":[`), etag); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(); err == nil {
		t.Fatal("Load of a broken catalog returned the old one without an error")
	}
}

// Один экземпляр каталога отдается всем запросам сразу.
func TestStoreLoaderConcurrentLoads(t *testing.T) {
	s := newCountingStore(t)
	if _, err := s.Put(context.Background(), catalogKey, []byte(catalogOf("A", "B")), ""); err != nil {
		t.Fatal(err)
	}
	l := catalogjson.NewStoreLoader(context.Background(), s, catalogKey)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			c, err := l.Load()
			if err != nil || c.Len() != 2 {
				t.Errorf("Load: %v", err)
				return
			}
			_ = c.Entries()
		})
	}
	wg.Wait()
}

// flakyStore fails GetIfChanged with err while it is set.
type flakyStore struct {
	blob.Store
	err atomic.Pointer[error]
}

func (f *flakyStore) GetIfChanged(ctx context.Context, key, etag string) (blob.Object, error) {
	if e := f.err.Load(); e != nil {
		return blob.Object{}, *e
	}
	return f.Store.GetIfChanged(ctx, key, etag)
}

// Сбой бакета (сеть, 5xx) не роняет витрину, пока есть разобранный каталог;
// пропавший каталог — ошибка: это не сбой связи, а факт о данных.
func TestStoreLoaderServesTheCachedCatalogOnATransientError(t *testing.T) {
	base := newCountingStore(t)
	if _, err := base.Put(context.Background(), catalogKey, []byte(catalogOf("A")), ""); err != nil {
		t.Fatal(err)
	}
	s := &flakyStore{Store: base}
	l := catalogjson.NewStoreLoader(context.Background(), s, catalogKey)
	first, err := l.Load()
	if err != nil {
		t.Fatal(err)
	}
	transient := errors.New("blobs3: get: status 503 ServiceUnavailable")
	s.err.Store(&transient)
	got, err := l.Load()
	if err != nil || got != first {
		t.Fatalf("Load during a 503 = %v, %v; want the cached catalog", got, err)
	}
	gone := fmt.Errorf("%w: %s (404)", blob.ErrNotFound, catalogKey)
	s.err.Store(&gone)
	if _, err := l.Load(); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Load after the catalog is gone: err = %v, want ErrNotFound", err)
	}
}

// Пока условный GET идет, остальные запросы ждут его результат, а не
// становятся в очередь со своими: шесть вызовов страницы — один GET.
func TestStoreLoaderSharesOneInFlightRead(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		failRead bool
	}{
		{name: "fresh"},
		{name: "stale", failRead: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				base := newCountingStore(t)
				if _, err := base.Put(t.Context(), catalogKey, []byte(catalogOf("A")), ""); err != nil {
					t.Fatal(err)
				}
				upstream := &flakyStore{Store: base}
				g := &gatedStore{Store: upstream}
				l := catalogjson.NewStoreLoader(t.Context(), g, catalogKey)
				if scenario.failRead {
					if _, err := l.Load(); err != nil {
						t.Fatal(err)
					}
					transient := errors.New("synthetic S3 503")
					upstream.err.Store(&transient)
					g.calls.Store(0)
				}
				_, lastConfirmed, _ := l.Freshness()
				g.gate = make(chan struct{})
				const n = 16
				var wg sync.WaitGroup
				for range n {
					wg.Go(func() {
						if c, err := l.Load(); err != nil || c.Len() != 1 {
							t.Errorf("Load: %v", err)
						}
					})
				}
				synctest.Wait()
				close(g.gate)
				wg.Wait()
				if c := g.calls.Load(); c != 1 {
					t.Fatalf("%d reads for %d concurrent loads, want 1", c, n)
				}
				degraded, confirmed, staleReads := l.Freshness()
				if scenario.failRead && (!degraded || confirmed != lastConfirmed || staleReads != 1) {
					t.Fatalf("stale status: degraded=%t, confirmed=%v, staleReads=%d", degraded, confirmed, staleReads)
				}
				if !scenario.failRead && (degraded || confirmed.IsZero() || staleReads != 0) {
					t.Fatalf("fresh status: degraded=%t, confirmed=%v, staleReads=%d", degraded, confirmed, staleReads)
				}
				if scenario.failRead {
					upstream.err.Store(nil)
					time.Sleep(time.Second) // advances the synctest clock
					if _, err := l.Load(); err != nil {
						t.Fatal(err)
					}
					degraded, confirmed, staleReads = l.Freshness()
					if degraded || !confirmed.After(lastConfirmed) || staleReads != 1 {
						t.Fatalf("recovered status: degraded=%t, confirmed=%v, staleReads=%d", degraded, confirmed, staleReads)
					}
				}
			})
		})
	}
}

// gatedStore holds every GetIfChanged until gate is closed and counts calls.
type gatedStore struct {
	blob.Store
	gate  chan struct{}
	calls atomic.Int64
}

func (g *gatedStore) GetIfChanged(ctx context.Context, key, etag string) (blob.Object, error) {
	g.calls.Add(1)
	if g.gate != nil {
		<-g.gate
	}
	return g.Store.GetIfChanged(ctx, key, etag)
}
