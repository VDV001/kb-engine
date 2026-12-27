package modelprices_test

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/domain"
)

func snapshot(t *testing.T, listing string) domain.ModelCatalog {
	t.Helper()
	c := modelprices.Cache{
		Path:    filepath.Join(t.TempDir(), "prices.json"),
		BaseURL: "https://example.test/v1", Now: time.Now,
		HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(listing))}, nil
		})},
	}
	if _, err := c.LoadCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	catalog, err := c.CachedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestCatalogContextTiers(t *testing.T) {
	catalog := snapshot(t, `{"data":[{"id":"long","pricing":{
		"input":"0.000000000001","output":"0.000000000005",
		"input_tiers":[{"min":0,"max":100001,"cost":"0.000000000001"},{"min":100001,"max":null,"cost":"0.000000000002"}],
		"output_tiers":[{"min":0,"max":100001,"cost":"0.000000000005"},{"min":100001,"cost":"0.000000000010"}],
		"input_cache_read":"0.000000000001","input_cache_write":"0.000000000003"
	}}]}`)
	for in, want := range map[int]int64{
		99_999:  99_997 + 1 + 3 + 2*5,
		100_000: 99_998 + 1 + 3 + 2*5,
		100_001: 99_999*2 + 1 + 3 + 2*10,
		100_002: 100_000*2 + 1 + 3 + 2*10,
	} {
		c, err := domain.NewModelCall(time.Now(), domain.CallAnswer, "long", in, 2, true, 0, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		c = c.WithDetails(domain.CallDetails{CacheRead: new(1), CacheWrite: new(1), Reasoning: new(2)})
		if got, ok := catalog.Tariffs["long"].Estimate(c); !ok || got != want {
			t.Errorf("input %d: got %d, %t, want %d", in, got, ok, want)
		}
	}
}

func TestCatalogIncompleteTariffs(t *testing.T) {
	const flat = `"input":"0.000001","output":"0.000002"`
	c, err := domain.NewModelCall(time.Now(), domain.CallAnswer, "bad", 5, 2, true, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	c = c.WithDetails(domain.CallDetails{CacheRead: new(0), CacheWrite: new(0)})
	for name, special := range map[string]string{
		"empty":         `"input_tiers":[]`,
		"missing first": `"input_tiers":[{"min":100001,"cost":"1"}]`,
		"missing last":  `"output_tiers":[{"min":0,"max":6,"cost":"1"}]`,
		"overlap":       `"input_tiers":[{"min":0,"max":6,"cost":"1"},{"min":5,"cost":"2"}]`,
		"gap":           `"input_tiers":[{"min":0,"max":6,"cost":"1"},{"min":7,"cost":"2"}]`,
		"missing cost":  `"input_tiers":[{"min":0}]`,
		"wrong type":    `"output_tiers":"invalid"`,
		"bad rate":      `"input_cache_write":"-1"`,
		"unknown":       `"input_cache_unknown":"1"`,
	} {
		t.Run(name, func(t *testing.T) {
			book := snapshot(t, `{"data":[{"id":"bad","pricing":{`+flat+`,`+special+`}},{"id":"flat","pricing":{`+flat+`}}]}`)
			tariff, found := book.Tariffs["bad"]
			if _, ok := tariff.Estimate(c); !found || ok || len(book.Prices) != 2 || len(book.Tariffs) != 1 {
				t.Fatalf("catalog = %+v, estimate ok = %t", book, ok)
			}
		})
	}
}

func TestCatalogTierOnlyAndCacheRates(t *testing.T) {
	book := snapshot(t, `{"data":[
		{"id":"free","pricing":{"input_tiers":[{"min":0,"cost":"0"}],"output":"0"}},
		{"id":"partial","pricing":{"input_cache_read":"0","input":"1"}},
		{"id":"read","pricing":{"input":"1","output":"0","input_cache_read":"0"}}
	]}`)
	c, err := domain.NewModelCall(time.Now(), domain.CallAnswer, "free", 2, 1, true, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := book.Tariffs["free"].Estimate(c); !ok || got != 0 {
		t.Fatal(got, ok)
	}
	c = c.WithDetails(domain.CallDetails{CacheRead: new(2)})
	if got, ok := book.Tariffs["read"].Estimate(c); !ok || got != 0 {
		t.Fatal(got, ok)
	}
	for _, id := range []string{"free", "partial"} {
		tariff, found := book.Tariffs[id]
		if _, ok := tariff.Estimate(c); !found || ok {
			t.Fatalf("%s: missing tariff or accepted unknown price", id)
		}
	}
}
