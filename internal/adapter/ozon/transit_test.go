package ozon_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/ozon"
)

type transitTransport func(*http.Request) (*http.Response, error)

func (f transitTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSellerKeyForbidden(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		deactivated bool
	}{
		{"deactivated", `{"message":"Api-Key is deactivated, use another one or generate a new one","detail":"private-detail"}`, true},
		{"role", `{"message":"Api-Key is missing a required role for a method","detail":"private-detail"}`, false},
		{"unknown", `{"message":"private-detail"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := ozon.Client{BaseURL: ozon.DefaultURL, HTTP: &http.Client{Transport: transitTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			_, err := client.Stocks(t.Context())
			if !errors.Is(err, ozon.ErrForbidden) || errors.Is(err, ozon.ErrKeyDeactivated) != tc.deactivated {
				t.Fatalf("unexpected refusal: %v", err)
			}
			if strings.Contains(err.Error(), "private-detail") || strings.Contains(err.Error(), "Api-Key") {
				t.Fatal("provider response was exposed")
			}
		})
	}
}

func TestStockTransitBatchesAndSumsBySKU(t *testing.T) {
	var skus []string
	for i := 1; i <= 101; i++ {
		skus = append(skus, strconv.Itoa(i))
	}
	calls := 0
	httpClient := &http.Client{Transport: transitTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body struct{ SKUs []string }
		if r.URL.Path != "/v1/analytics/stocks" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatalf("bad request %s: %+v", r.URL.Path, body)
		}
		if calls == 1 && len(body.SKUs) != 100 || calls == 2 && len(body.SKUs) != 1 {
			t.Fatalf("batch %d has %d SKU", calls, len(body.SKUs))
		}
		payload := `{"items":[{"sku":1,"outbound_pending_delivery":2,"transit_stock_count":0,"requested_stock_count":99},{"sku":1,"outbound_pending_delivery":3,"transit_stock_count":0}]}`
		if calls == 2 {
			payload = `{"items":[{"sku":101,"transit_stock_count":4}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}
	got, err := (ozon.Client{BaseURL: ozon.DefaultURL, HTTP: httpClient}).StockTransit(t.Context(), skus)
	if err != nil || calls != 2 || len(got) != 2 {
		t.Fatalf("balances = %+v, calls = %d, err = %v", got, calls, err)
	}
	if p := got["1"]; p.ToCustomer == nil || *p.ToCustomer != 5 || p.ToWarehouse == nil || *p.ToWarehouse != 0 {
		t.Errorf("SKU 1 = %+v, want 5 to customers and 0 in supplies", p)
	}
	if p := got["101"]; p.ToCustomer != nil || p.ToWarehouse == nil || *p.ToWarehouse != 4 {
		t.Errorf("SKU 101 = %+v, want unknown to customers and 4 in supplies", p)
	}
}

func TestTransitKeepsSuccessfulBatches(t *testing.T) {
	skus := make([]string, 101)
	for i := range skus {
		skus[i] = strconv.Itoa(i + 1)
	}
	calls := 0
	client := ozon.Client{BaseURL: ozon.DefaultURL, HTTP: &http.Client{Transport: transitTransport(func(_ *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"items":[{"sku":"1","outbound_pending_delivery":0,"transit_stock_count":3}]}`))}, nil
		}
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}}
	got, err := client.StockTransit(t.Context(), skus)
	if err == nil || calls != 2 || got["1"].ToCustomer == nil || *got["1"].ToCustomer != 0 || got["1"].ToWarehouse == nil || *got["1"].ToWarehouse != 3 || got["101"].ToCustomer != nil {
		t.Errorf("partial transit: calls=%d, rows=%d, err=%v", calls, len(got), err)
	}
}

func TestIncompletePostingPageFails(t *testing.T) {
	client := ozon.Client{BaseURL: ozon.DefaultURL, HTTP: &http.Client{Transport: transitTransport(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"has_next":true,"postings":[{}]}`))}, nil
	})}}
	if rows, err := client.Postings(t.Context(), time.Now(), time.Now()); err == nil || rows != nil {
		t.Fatal("partial page was accepted as a complete report")
	}
}

func TestBrokenContinuation(t *testing.T) {
	for _, kind := range []string{"postings", "returns"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			client := ozon.Client{BaseURL: ozon.DefaultURL, HTTP: &http.Client{Transport: transitTransport(func(*http.Request) (*http.Response, error) {
				calls++
				if calls > 3 {
					t.Fatal("repeated cursor requested again")
				}
				id := []string{"1", "2", "1"}[calls-1]
				body := `{"has_next":true,"cursor":"` + id + `","postings":[{}],"returns":[{"id":` + id + `}]}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			now := time.Now()
			if kind == "postings" {
				if got, err := client.Postings(t.Context(), now, now); err == nil || got != nil {
					t.Fatal("partial postings accepted")
				}
			} else if got, err := client.Returns(t.Context(), now, now); err == nil || got != nil {
				t.Fatal("partial returns accepted")
			}
			if calls != 3 {
				t.Fatal("failed before the repeated cursor")
			}
		})
	}
}

func TestStockPageCompletion(t *testing.T) {
	const item = `{"product_id":1,"offer_id":"a","stocks":[{"sku":11,"type":"fbo","present":1}]}`
	for _, tc := range []struct {
		name  string
		pages []string
		ok    bool
	}{
		{"normal", []string{`{"cursor":"A","total":2,"items":[` + item + `]}`, `{"cursor":"","total":2,"items":[{"product_id":2,"stocks":[]}]}`}, true},
		{"complete with cursor", []string{`{"cursor":"A","total":1,"items":[` + item + `]}`}, true},
		{"total_items completes with cursor", []string{`{"cursor":"A","total_items":1,"items":[` + item + `]}`}, true},
		{"total_items remains known on later pages", []string{`{"cursor":"A","total_items":2,"items":[` + item + `]}`, `{"cursor":"B","items":[{"product_id":2,"stocks":[]}]}`}, true},
		{"total_items overrides legacy total on short page", []string{`{"cursor":"","total":1,"total_items":2,"items":[` + item + `]}`}, false},
		{"total_items zero conflicts with items", []string{`{"cursor":"","total_items":0,"items":[` + item + `]}`}, false},
		{"total_items is negative", []string{`{"cursor":"","total_items":-1,"items":[]}`}, false},
		{"short final page", []string{`{"cursor":"","total":2,"items":[` + item + `]}`}, false},
		{"short without repeated total", []string{`{"cursor":"A","total":2,"items":[` + item + `]}`, `{"cursor":"","items":[]}`}, false},
		{"duplicate product", []string{`{"cursor":"A","total":2,"items":[` + item + `]}`, `{"cursor":"B","total":2,"items":[` + item + `]}`}, false},
		{"cycle", []string{`{"cursor":"A","items":[` + item + `]}`, `{"cursor":"B","items":[{"product_id":2}]}`, `{"cursor":"A","items":[{"product_id":3}]}`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := ozon.Client{BaseURL: ozon.DefaultURL, HTTP: &http.Client{Transport: transitTransport(func(req *http.Request) (*http.Response, error) {
				body := `{"items":[]}`
				if req.URL.Path == "/v4/product/info/stocks" {
					if calls >= len(tc.pages) {
						t.Fatal("unexpected next page")
					}
					body = tc.pages[calls]
					calls++
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			got, err := client.Stocks(t.Context())
			if (err == nil) != tc.ok || calls != len(tc.pages) || (!tc.ok && got != nil) || (tc.ok && (len(got) != 1 || got[0].Qty != 1)) {
				t.Fatalf("calls=%d stock=%v error=%v", calls, got, err)
			}
		})
	}
}
