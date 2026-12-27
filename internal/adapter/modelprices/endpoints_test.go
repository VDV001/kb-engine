package modelprices_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/modelprices"
)

const publicGateway = "https://ai-gateway.vercel.sh/v1"
const endpointID = "example/model-1.2"

func endpointCache(t *testing.T, reply func() string) *modelprices.Cache {
	t.Helper()
	return &modelprices.Cache{BaseURL: publicGateway, HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != publicGateway+"/models/"+endpointID+"/endpoints" ||
			len(r.Header) != 0 || r.Body != nil {
			t.Fatalf("unexpected public request: %v", r)
		}
		w := httptest.NewRecorder()
		_, _ = w.WriteString(reply())
		return w.Result(), nil
	})}}
}

func TestProviderEndpoints(t *testing.T) {
	rate := "0.000000000001"
	cache := endpointCache(t, func() string {
		return fmt.Sprintf(`{"data":{"id":"example/model-1.2","endpoints":[
			{"provider_name":"one-ai","status":0,"pricing":{"prompt":"%s","completion":"0","input_cache_read":0,"input_cache_write":"0.000012345678"}},
			{"provider_name":"two_2","status":1,"pricing":{"prompt":"bad","completion":0.0000005,"input_cache_read":"-1"}}
		]}}`, rate)
	})
	for _, want := range []string{"0.000001", "1.25"} {
		got, err := cache.ProviderEndpoints(t.Context(), endpointID)
		expected := []modelprices.ProviderEndpoint{
			{Provider: "one-ai", In: want, Out: "0", CacheRead: "0", CacheWrite: "12.345678", Availability: "available"},
			{Provider: "two_2", Out: "0.5", Availability: "unavailable"},
		}
		if err != nil || !slices.Equal(got, expected) {
			t.Fatalf("got %+v, %v, want %+v", got, err, expected)
		}
		rate = "0.00000125"
	}
}

func TestProviderEndpointsConflictingRates(t *testing.T) {
	cache := endpointCache(t, func() string {
		return `{"data":{"id":"example/model-1.2","endpoints":[
			{"provider_name":"one","status":1,"pricing":{"prompt":"0","completion":"0.000002","input_cache_read":"0"}},
			{"provider_name":"one","status":0,"pricing":{"prompt":"0.000001","completion":"0.0000020"}},
			{"provider_name":"one","status":1,"pricing":{"prompt":"0","completion":"0.000002","input_cache_read":"0"}}
		]}}`
	})
	got, err := cache.ProviderEndpoints(t.Context(), endpointID)
	want := modelprices.ProviderEndpoint{Provider: "one", Out: "2", Availability: "available"}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestProviderEndpointsUnknownStatus(t *testing.T) {
	for _, field := range []string{"", `,"status":null`, `,"status":"0"`, `,"status":false`, `,"status":0.5`, `,"status":{}`} {
		cache := endpointCache(t, func() string {
			return `{"data":{"id":"example/model-1.2","endpoints":[{"provider_name":"one"` + field + `}]}}`
		})
		got, err := cache.ProviderEndpoints(t.Context(), endpointID)
		if err != nil || len(got) != 1 || got[0].Availability != "unknown" {
			t.Errorf("%s: %+v, %v", field, got, err)
		}
	}
}

func TestProviderEndpointsRejectInvalidData(t *testing.T) {
	for _, body := range []string{
		`{"data":{"id":"other/model","endpoints":[]}}`,
		`{"data":{"id":"example/model-1.2"}}`,
		`{"data":{"id":"example/model-1.2","endpoints":[]}}` + strings.Repeat(" ", 1<<20),
	} {
		cache := endpointCache(t, func() string { return body })
		if _, err := cache.ProviderEndpoints(t.Context(), endpointID); err == nil {
			t.Error("invalid response accepted")
		}
	}
	for _, provider := range []string{"", "Upper", "a/b", "я", "a b", strings.Repeat("a", 80)} {
		cache := endpointCache(t, func() string {
			return fmt.Sprintf(`{"data":{"id":"example/model-1.2","endpoints":[{"provider_name":%q,"status":0}]}}`, provider)
		})
		if got, _ := cache.ProviderEndpoints(t.Context(), endpointID); len(got) != 0 {
			t.Errorf("accepted %q", provider)
		}
	}
}

func TestProviderEndpointsOnlyExactGateway(t *testing.T) {
	cache := endpointCache(t, func() string {
		t.Fatal("invalid request reached transport")
		return ""
	})
	for _, base := range []string{"https://elsewhere.invalid/v1", publicGateway + "/", publicGateway + "?x", publicGateway + ".evil"} {
		cache.BaseURL = base
		if _, err := cache.ProviderEndpoints(t.Context(), endpointID); err == nil {
			t.Errorf("accepted %s", base)
		}
	}
	cache.BaseURL = publicGateway
	for _, id := range []string{"a", "a/..", "a/b/c", "a/b?x", "a/%2f", "a/b#c"} {
		if _, err := cache.ProviderEndpoints(t.Context(), id); err == nil {
			t.Errorf("accepted %s", id)
		}
	}
}

func TestProviderEndpointsNoRedirect(t *testing.T) {
	hits := 0
	cache := &modelprices.Cache{BaseURL: publicGateway, HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		hits++
		if hits > 1 {
			t.Fatal("followed redirect")
		}
		w := httptest.NewRecorder()
		http.Redirect(w, r, "https://elsewhere.invalid/", http.StatusFound)
		return w.Result(), nil
	})}}
	if _, err := cache.ProviderEndpoints(t.Context(), endpointID); err == nil || hits != 1 {
		t.Fatalf("hits=%d err=%v", hits, err)
	}
}
