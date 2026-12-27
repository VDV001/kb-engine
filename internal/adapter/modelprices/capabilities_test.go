package modelprices_test

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestCatalogCapabilities(t *testing.T) {
	book := snapshot(t, `{"data":[
		{"id":"flat","pricing":{"input":"1","output":"2"}},
		{"id":"tags","tags":["tool-use","structured-output","reasoning"]},
		{"id":"params","supported_parameters":["tools","response_format","reasoning_effort"]},
		{"id":"reason","supported_parameters":["reasoning"]},
		{"id":"controls","reasoning_options":[{"type":"toggle"}]},
		{"id":"levels","reasoning_options":[{"type":"effort","values":["low","high"]}]},
		{"id":"budget","reasoning_options":[null,{"type":123},{"type":"budget_tokens","min":1024}]},
		{"id":"empty","reasoning_options":[{"unknown":true},"effort"]},
		{"id":"vision","name":"Vision","modalities":{"input":["text","image"],"output":["text"]}},
		{"id":"unknown","name":"Tools Reasoning","type":"language",
		 "modalities":{"input":["text"],"output":["image"]},"tags":["vision","json","no-tool-use","reasoning-preview"],
		 "supported_parameters":["tool_choice","response_format_hint"],"reasoning_options":["unknown"]}
	]}`)
	allText := domain.ModelCapabilities{Tools: true, StructuredOutput: true, Reasoning: true}
	want := map[string]domain.ModelCapabilities{
		"tags": allText, "params": {Tools: true, Reasoning: true},
		"reason": {Reasoning: true}, "controls": {Reasoning: true},
		"levels": {Reasoning: true}, "budget": {Reasoning: true},
		"vision": {ImageInput: true},
	}
	if !maps.Equal(book.Capabilities, want) {
		t.Fatalf("capabilities after cache round trip = %+v, want %+v", book.Capabilities, want)
	}
	if len(book.Names) != 10 || len(book.Prices) != 1 || book.Names["vision"] != "Vision" {
		t.Fatalf("unpriced models: %+v", book)
	}
}

func TestCatalogMalformedMetadata(t *testing.T) {
	book := snapshot(t, `{"data":[
		{"id":"tier","modalities":{"input":"image"},"tags":["tool-use"],"supported_parameters":{},
		 "reasoning_options":true,"pricing":{"input":"1","output":"2","input_tiers":[{"min":0,"cost":"1"}]}},
		{"id":"other","tags":"reasoning","modalities":{"input":["image"]},"supported_parameters":["response_format"]},
		{"id":"bad","tags":["reasoning",false],"modalities":42,"supported_parameters":"tools","reasoning_options":{"unknown":true}}
	]}`)
	want := map[string]domain.ModelCapabilities{
		"tier":  {Tools: true},
		"other": {ImageInput: true},
	}
	if !maps.Equal(book.Capabilities, want) || len(book.Names) != 3 || len(book.Prices) != 1 ||
		len(book.Tariffs["tier"].Input) != 1 {
		t.Fatalf("catalog = %+v", book)
	}
}

func TestCatalogLegacyNamesWithoutCapabilities(t *testing.T) {
	cache := modelprices.Cache{Path: filepath.Join(t.TempDir(), "prices.json")}
	raw := []byte(`{"names":{"a":"Alpha","b":"Beta"},"prices":{"a":{"input":"1","output":"2"}}}`)
	if err := os.WriteFile(cache.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	book, err := cache.CachedCatalog()
	if err != nil || book.ExactOnly || len(book.Capabilities) != 0 || len(book.Prices) != 1 || book.Names["b"] != "Beta" {
		t.Fatal(book, err)
	}
}

func TestBadCachedCapabilityKeepsPrices(t *testing.T) {
	cache := modelprices.Cache{Path: filepath.Join(t.TempDir(), "prices.json")}
	raw := []byte(`{"names":{"a":"Alpha","b":"Beta"},"prices":{"a":{"input":"1","output":"2"}},
		"effortSource":"https://ai-gateway.vercel.sh/v1","reasoningEfforts":{"a":["low","bogus"],"b":42},
		"capabilities":{"a":{"tools":"true","imageInput":true},"b":42}}`)
	if err := os.WriteFile(cache.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cache.BaseURL = "https://ai-gateway.vercel.sh/v1"
	book, err := cache.CachedCatalog()
	if len(book.ReasoningEfforts) != 1 || !slices.Equal(book.ReasoningEfforts["a"], []string{"low"}) {
		t.Fatal(book.ReasoningEfforts)
	}
	if err != nil || len(book.Prices) != 1 || len(book.Capabilities) != 1 ||
		book.Capabilities["a"] != (domain.ModelCapabilities{ImageInput: true}) {
		t.Fatal(book, err)
	}
}

func TestReasoningEffortsByGateway(t *testing.T) {
	const listing = `{"data":[
		{"id":"generic","pricing":{"input":"1","output":"2"},"tags":["reasoning"],"supported_parameters":["reasoning_effort"]},
		{"id":"both","reasoning_options":[null,{"type":"toggle","values":["none"]},{"type":"effort","values":["high","bad","low","max","high"]}],
		 "reasoning":{"supported_efforts":["none","medium","xhigh","max","unknown","medium"],"mandatory":true}},
		{"id":"all","reasoning":{"supported_efforts":null,"mandatory":false}},
		{"id":"required","reasoning":{"supported_efforts":null,"mandatory":true}},
		{"id":"missing","reasoning":{"mandatory":true}},
		{"id":"empty","reasoning":{"supported_efforts":[]}},
		{"id":"invalid","reasoning":{"supported_efforts":null,"mandatory":"false"},"reasoning_options":[{"type":"effort","values":"max"}]},
		{"id":"mixed","reasoning":{"supported_efforts":["high",42]},"reasoning_options":[{"type":"effort","values":["high",false]}]},
		{"id":"bad","reasoning":null,"reasoning_options":[{"type":"budget_tokens","values":["high"]}]},
		{"id":"only-none","reasoning":{"supported_efforts":["none"],"mandatory":true}},
		{"id":"optional","reasoning":{"supported_efforts":["none","low"]}}
	]}`
	for baseURL, want := range map[string]map[string][]string{
		"https://ai-gateway.vercel.sh/v1/": {"both": {"high", "low", "max"}},
		"https://openrouter.ai/api/v1": {
			"both":     {"medium", "xhigh"},
			"all":      {"none", "minimal", "low", "medium", "high", "xhigh"},
			"required": {"minimal", "low", "medium", "high", "xhigh"},
			"optional": {"none", "low"},
		},
		"https://openrouter.ai.example.test/api/v1": {},
	} {
		t.Run(baseURL, func(t *testing.T) {
			cache := modelprices.Cache{
				Path: filepath.Join(t.TempDir(), "prices.json"), BaseURL: baseURL, Now: time.Now,
				HTTP: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodGet || req.URL.String() != strings.TrimRight(baseURL, "/")+"/models" {
						t.Fatalf("unexpected request: %v", req.URL)
					}
					w := httptest.NewRecorder()
					_, _ = io.WriteString(w, listing)
					return w.Result(), nil
				})},
			}
			check := func(book domain.ModelCatalog, err error) {
				t.Helper()
				if err != nil || !maps.EqualFunc(book.ReasoningEfforts, want, slices.Equal[[]string]) ||
					len(book.Prices) != 1 || !book.Capabilities["generic"].Reasoning {
					t.Fatalf("catalog = %+v, want efforts %v, error %v", book, want, err)
				}
			}
			check(cache.LoadCatalog(t.Context()))
			check(cache.CachedCatalog())
			if baseURL == "https://openrouter.ai/api/v1" {
				raw, err := os.ReadFile(cache.Path)
				if err != nil {
					t.Fatal(err)
				}
				bad := strings.Replace(string(raw), `"xhigh"`, `"max"`, 1)
				if bad == string(raw) {
					t.Fatal("negative control did not modify the cache")
				}
				if err := os.WriteFile(cache.Path, []byte(bad), 0o600); err != nil {
					t.Fatal(err)
				}
				book, err := cache.CachedCatalog()
				for model, levels := range book.ReasoningEfforts {
					if slices.Contains(levels, "max") {
						t.Fatalf("%s accepted the Vercel-only level: %v", model, levels)
					}
				}
				if err != nil || len(book.Prices) != 1 {
					t.Fatal(book, err)
				}
			}
			cache.BaseURL = "https://other.test/v1"
			if book, err := cache.CachedCatalog(); err != nil || len(book.ReasoningEfforts) != 0 {
				t.Fatalf("efforts leaked across gateways: %v, %v", book.ReasoningEfforts, err)
			}
		})
	}
}
