package modelprices_test

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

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
		"capabilities":{"a":{"tools":"true","imageInput":true},"b":42}}`)
	if err := os.WriteFile(cache.Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	book, err := cache.CachedCatalog()
	if err != nil || len(book.Prices) != 1 || len(book.Capabilities) != 1 ||
		book.Capabilities["a"] != (domain.ModelCapabilities{ImageInput: true}) {
		t.Fatal(book, err)
	}
}
