package yandexmarket

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestShopUsesReadEndpoints(t *testing.T) {
	var calls int
	c := New("test-key")
	c.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "api.partner.market.yandex.ru" || req.Header.Get("Api-Key") != "test-key" {
			t.Fatalf("wrong destination or authorization")
		}
		var response string
		switch req.URL.Path {
		case "/v2/campaigns":
			response = `{"campaigns":[{"id":12,"business":{"id":45}}]}`
		case "/v1/businesses/45/orders":
			body, _ := io.ReadAll(req.Body)
			if req.Method != "POST" || !strings.Contains(string(body), `"campaignIds":[12]`) {
				t.Fatalf("wrong order query: %s", body)
			}
			response = `{"orders":[{"orderId":27,"status":"DELIVERED","creationDate":"2026-12-01T12:30:00+03:00","items":[{"offerId":"SK-1","count":2}],"buyer":{"phone":"private"}}],"paging":{}}`
		case "/v2/campaigns/12/offers/stocks":
			if req.URL.Query().Get("pageToken") == "" {
				response = `{"status":"OK","result":{"paging":{"nextPageToken":"next"},"warehouses":[{"warehouseId":5,"offers":[{"offerId":"SK-1","stocks":[{"type":"FIT","count":8},{"type":"AVAILABLE","count":3}]}]}]}}`
			} else {
				response = `{"status":"OK","result":{"warehouses":[{"warehouseId":6,"offers":[{"offerId":"SK-2","stocks":[{"type":"AVAILABLE","count":4}]}]}]}}`
			}
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	shop, err := c.Shop(t.Context(), 12, "2026-12-01", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 4 || len(shop.Orders) != 1 || shop.Orders[0].ID != 27 || len(shop.Stocks) != 2 || shop.Stocks[0].Available == nil || *shop.Stocks[0].Available != 3 {
		t.Fatalf("unexpected shop view: %+v, calls=%d", shop, calls)
	}
}
