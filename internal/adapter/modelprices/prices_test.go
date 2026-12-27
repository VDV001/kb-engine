package modelprices_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/modelprices"
)

const listing = `{"data":[
 {"id":"anthropic/claude-haiku-5.5","pricing":{"input":"0.0000001","output":"0.0000005","input_tiers":[{"cost":"0.0000005","min":100001}]}},
 {"id":"openai/no-price","name":"Quiet Tide" },
 {"id":"bad/price","pricing":{"input":"дешево","output":"0"}}
]}`

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func client(t *testing.T, hits *int, status int) *http.Client {
	t.Helper()
	return &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		(*hits)++
		if r.URL.Path != "/v1/models" || r.Method != http.MethodGet {
			t.Fatalf("unexpected request: %v", r.URL)
		}
		w := httptest.NewRecorder()
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.WriteString(listing)
		}
		return w.Result(), nil
	})}
}

// Цены берутся из списка моделей шлюза раз в сутки и лежат в кэше (0600):
// модель без цены или с испорченной ценой — просто без цены, а не ошибка всего списка.
func TestCache_fetchesOnceADay(t *testing.T) {
	hits := 0
	hc := client(t, &hits, http.StatusOK)
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	c := modelprices.Cache{Path: filepath.Join(t.TempDir(), "prices.json"), HTTP: hc, BaseURL: "https://example.test/v1", Now: func() time.Time { return now }}
	book, err := c.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p, ok := book["anthropic/claude-haiku-5.5"]
	if in, out := p.PerMillion(); !ok || in != "0.1" || out != "0.5" {
		t.Fatalf("haiku: %v %q %q", ok, in, out)
	}
	if _, ok := book["openai/no-price"]; ok {
		t.Fatal("модель без цены получила цену")
	}
	if _, ok := book["bad/price"]; ok {
		t.Fatal("испорченная цена принята")
	}
	if st, err := os.Stat(c.Path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("кэш: %v %v", st, err)
	}
	catalog, err := c.LoadCatalog(t.Context())
	if err != nil || len(catalog.Names) != 3 || catalog.Names["openai/no-price"] != "Quiet Tide" || hits != 1 {
		t.Fatalf("cached catalog: %+v, hits=%d err=%v", catalog, hits, err)
	}
	now = now.Add(23 * time.Hour)
	if _, err := c.Load(t.Context()); err != nil || hits != 1 {
		t.Fatalf("через 23 ч: hits=%d err=%v", hits, err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := c.Load(t.Context()); err != nil || hits != 2 {
		t.Fatalf("через 25 ч: hits=%d err=%v", hits, err)
	}
}

// Шлюз недоступен — старый кэш служит дальше, ошибка сказана; кэша нет — пусто и ошибка.
func TestCache_staleWhenGatewayDown(t *testing.T) {
	hits := 0
	hc := client(t, &hits, http.StatusOK)
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	c := modelprices.Cache{Path: filepath.Join(t.TempDir(), "prices.json"), HTTP: hc, BaseURL: "https://example.test/v1", Now: func() time.Time { return now }}
	if _, err := c.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	hc.Transport = transport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	now = now.Add(48 * time.Hour)
	book, err := c.Load(t.Context())
	if err == nil || len(book) != 1 {
		t.Fatalf("старый кэш: %d цен, err=%v", len(book), err)
	}
	empty := modelprices.Cache{Path: filepath.Join(t.TempDir(), "none.json"), HTTP: hc, BaseURL: "https://example.test/v1", Now: func() time.Time { return now }}
	if book, err := empty.Load(t.Context()); err == nil || len(book) != 0 {
		t.Fatalf("без кэша: %d цен, err=%v", len(book), err)
	}
}

// Шлюз не ответил — следующие 10 минут в сеть не ходим: без сети «Деньги»
// иначе висели бы по сроку запроса на каждом открытии.
func TestCache_backsOffAfterFailure(t *testing.T) {
	hits := 0
	hc := client(t, &hits, http.StatusBadGateway)
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	c := &modelprices.Cache{Path: filepath.Join(t.TempDir(), "prices.json"), HTTP: hc, BaseURL: "https://example.test/v1", Now: func() time.Time { return now }}
	for range 3 {
		if _, err := c.Load(t.Context()); err == nil {
			t.Fatal("отказ шлюза без ошибки")
		}
	}
	if hits != 1 {
		t.Fatalf("за минуту в шлюз ходили %d раз", hits)
	}
	now = now.Add(11 * time.Minute)
	_, _ = c.Load(t.Context())
	if hits != 2 {
		t.Fatalf("через 11 минут hits=%d", hits)
	}
}

func TestPriceOnlyCacheKeepsExactIDs(t *testing.T) {
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "prices.json")
	raw := []byte(`{"fetchedAt":"2026-11-07T12:00:00Z","prices":{"test/silver-cloud":{"input":"0.000001","output":"0.000002"}}}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	hits := 0
	c := modelprices.Cache{Path: path, HTTP: client(t, &hits, http.StatusOK), BaseURL: "https://example.test/v1", Now: func() time.Time { return now }}
	catalog, err := c.LoadCatalog(t.Context())
	if err != nil || hits != 0 || len(catalog.Prices) != 1 || len(catalog.Tariffs) != 0 {
		t.Fatal(catalog, hits, err)
	}
	if got, ok := catalog.Prices["test/silver-cloud"].CheckedCost(2, 3); !ok || got != 8_000_000 {
		t.Fatal("legacy flat price", got, ok)
	}
	if _, ok := catalog.Index().Resolve("Silver Cloud"); ok {
		t.Fatal("legacy cache cannot rule out a collision with an unpriced ID")
	}
	if _, ok := catalog.Index().Resolve("test/silver-cloud"); !ok {
		t.Fatal("legacy ID lost")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, raw) {
		t.Fatal("legacy cache rewritten", err)
	}
}
