package wildberries

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestStocksContracts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		client := &Client{Token: "test", HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			var req stockRequest
			decodeRequest(t, r, &req)
			if r.Method != http.MethodPost || req.NmIDs == nil || len(req.NmIDs) != 0 || req.Offset != 0 || req.Limit != 250000 {
				t.Fatalf("request: %+v", req)
			}
			calls++
			switch r.URL.String() {
			case DefaultWBStocksURL:
				return response(200, `{"data":{"items":[{"nmId":8,"chrtId":9,"warehouseId":-999999,"warehouseName":"Склад WB РФ","quantity":43,"inWayToClient":14,"inWayFromClient":11}]}}`), nil
			case DefaultSellerStocksURL:
				return response(204, ""), nil
			default:
				t.Fatal("unexpected endpoint")
				return nil, nil
			}
		})}}
		wb, err := client.WBStocks(t.Context())
		if err != nil || len(wb.Rows) != 1 || wb.Rows[0].WarehouseID != -999999 || *wb.Rows[0].Quantity != 43 || *wb.Rows[0].InWayToClient != 14 || *wb.Rows[0].InWayFromClient != 11 || wb.LoadedAt == "" {
			t.Fatalf("WB: %+v %v", wb, err)
		}
		seller, err := client.SellerStocks(t.Context())
		if err != nil || seller.Rows == nil || len(seller.Rows) != 0 || seller.LoadedAt == "" || calls != 2 {
			t.Fatalf("seller: %+v %v", seller, err)
		}
	})
}

func TestStockInvalidQuantityAndDuplicate(t *testing.T) {
	for _, body := range []string{
		`{"data":{"items":[{"nmId":1,"chrtId":2,"warehouseId":-999999}]}}`,
		`{"data":{"items":[{"nmId":1,"chrtId":2,"warehouseId":-999999,"quantity":1},{"nmId":1,"chrtId":2,"warehouseId":-999999,"quantity":2}]}}`,
	} {
		c := fakeClient(t, DefaultWBStocksURL, func(*http.Request) (*http.Response, error) {
			return response(200, body), nil
		})
		if _, err := c.WBStocks(t.Context()); !errors.Is(err, ErrMalformed) {
			t.Fatalf("expected malformed, got %v", err)
		}
	}
}

func TestSellerBaseToken(t *testing.T) {
	c := &Client{Token: testAnalyticsToken("seller-base-stock", 1, "fixture"), HTTP: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("base token must not request seller stock")
		return nil, nil
	})}}
	if _, err := c.SellerStocks(t.Context()); !errors.Is(err, ErrSellerToken) {
		t.Fatal(err)
	}
}

func TestFunnelContract(t *testing.T) {
	c := fakeClient(t, DefaultFunnelURL, func(r *http.Request) (*http.Response, error) {
		var req funnelRequest
		decodeRequest(t, r, &req)
		if req.SelectedPeriod.Start != "2026-12-01" || req.SelectedPeriod.End != "2026-12-08" || req.Limit != 1000 || req.Offset != 0 {
			t.Fatalf("unexpected request: %+v", req)
		}
		return response(200, `{"data":{"products":[{"product":{"nmId":1,"title":"item"},"statistic":{"selected":{"period":{"start":"2026-12-01","end":"2026-12-08"},"orderCount":0}}}],"currency":"RUB"}}`), nil
	})
	rows, err := c.Funnel(t.Context(), from, to)
	if err != nil || len(rows) != 1 || rows[0].Statistic.Selected.OrderCount == nil || *rows[0].Statistic.Selected.OrderCount != 0 || rows[0].Statistic.Selected.BuyoutCount != nil {
		t.Fatalf("report: %+v %v", rows, err)
	}
}

func TestStockRateGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		c := fakeClient(t, DefaultWBStocksURL, func(*http.Request) (*http.Response, error) {
			return response(204, ""), nil
		})
		for range 2 {
			if _, err := c.WBStocks(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if time.Since(started) < 20*time.Second {
			t.Fatal("rate gate not enforced")
		}
	})
}

func TestStockPaginationAnd204(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		started := time.Now()
		c := fakeClient(t, DefaultWBStocksURL, func(r *http.Request) (*http.Response, error) {
			var req stockRequest
			decodeRequest(t, r, &req)
			if req.Limit != 1 || req.Offset != calls || time.Since(started) != time.Duration(calls)*20*time.Second {
				t.Fatalf("bad pagination: %+v", req)
			}
			calls++
			switch calls {
			case 1:
				return response(200, `{"data":{"items":[{"nmId":1,"chrtId":2,"warehouseId":-999999,"quantity":1}]}}`), nil
			case 2:
				return response(200, `{"data":{"items":[{"nmId":1,"chrtId":3,"warehouseId":-999999,"quantity":0}]}}`), nil
			default:
				return response(204, ""), nil
			}
		})
		report, err := c.stocks(t.Context(), DefaultWBStocksURL, &c.stockWBGate, 1)
		if err != nil || len(report.Rows) != 2 || calls != 3 || *report.Rows[1].Quantity != 0 {
			t.Fatalf("report: %+v %v", report, err)
		}
	})
}

func TestFunnelEmpty(t *testing.T) {
	c := fakeClient(t, DefaultFunnelURL, func(*http.Request) (*http.Response, error) {
		return response(200, "[]"), nil
	})
	rows, err := c.Funnel(t.Context(), from, to)
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("report: %+v %v", rows, err)
	}
}

func testAnalyticsToken(sid string, acc int, id string) string {
	payload := fmt.Sprintf(`{"sid":%q,"acc":%d,"id":%q}`, sid, acc, id)
	return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
}

func fullFunnelPage(t *testing.T, offset int) string {
	t.Helper()
	rows := make([]FunnelRow, funnelLimit)
	for i := range rows {
		rows[i].Product.NmID = int64(offset + i + 1)
		rows[i].Statistic.Selected.Period = datePeriod{from.Format(time.DateOnly), to.Format(time.DateOnly)}
	}
	body, err := json.Marshal(map[string]any{"data": map[string]any{"products": rows}})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestBaseFunnelBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		start := time.Now()
		c := &Client{Token: testAnalyticsToken("base-bounded", 1, "first"), HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			return response(200, fullFunnelPage(t, 0)), nil
		})}}
		rows, err := c.Funnel(t.Context(), from, to)
		if !errors.Is(err, ErrFunnelBaseLimit) || rows != nil || calls != 1 || time.Since(start) != 0 {
			t.Fatalf("rows=%d calls=%d err=%v elapsed=%s", len(rows), calls, err, time.Since(start))
		}
		c.Token = testAnalyticsToken("base-bounded", 1, "replacement")
		rows, err = c.Funnel(t.Context(), from, to)
		if !errors.Is(err, ErrFunnelBaseRate) || rows != nil || calls != 1 || time.Since(start) != 0 {
			t.Fatalf("cooldown: calls=%d err=%v", calls, err)
		}
	})
}

func TestFunnelPersonalPagination(t *testing.T) {
	for _, bad := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			start := time.Now()
			c := fakeClient(t, DefaultFunnelURL, func(r *http.Request) (*http.Response, error) {
				var req funnelRequest
				decodeRequest(t, r, &req)
				if req.Offset != calls*funnelLimit || time.Since(start) != time.Duration(calls)*20*time.Second {
					t.Fatalf("bad offset or pacing: %+v", req)
				}
				calls++
				if calls == 1 {
					return response(200, fullFunnelPage(t, 0)), nil
				}
				if bad {
					return response(200, fullFunnelPage(t, 0)), nil
				}
				return response(200, "[]"), nil
			})
			rows, err := c.Funnel(t.Context(), from, to)
			if calls != 2 || (bad && (!errors.Is(err, ErrMalformed) || rows != nil)) || (!bad && (err != nil || len(rows) != funnelLimit)) {
				t.Fatalf("bad=%v rows=%d calls=%d err=%v", bad, len(rows), calls, err)
			}
		})
	}
}

func TestSellerMethodGateSharedAcrossClients(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var times []time.Time
		start := time.Now()
		transport := transportFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == DefaultWBStocksURL {
				mu.Lock()
				times = append(times, time.Now())
				mu.Unlock()
			}
			return response(204, ""), nil
		})
		client := func(sid, id string) *Client {
			return &Client{Token: testAnalyticsToken(sid, 3, id), HTTP: &http.Client{Transport: transport}}
		}
		a, b := client("shared-seller", "one"), client("shared-seller", "two")
		var wg sync.WaitGroup
		for _, c := range []*Client{a, b} {
			wg.Go(func() {
				if _, err := c.WBStocks(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if len(times) != 2 || times[1].Sub(times[0]) != 20*time.Second {
			t.Fatalf("shared timings %v", times)
		}
		// Another method and another seller have separate budgets.
		if _, err := b.SellerStocks(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := client("other-seller", "one").WBStocks(t.Context()); err != nil {
			t.Fatal(err)
		}
		if time.Since(start) != 20*time.Second {
			t.Fatal("independent gate blocked")
		}
		if _, err := client("shared-seller", "replacement").WBStocks(t.Context()); err != nil {
			t.Fatal(err)
		}
		if time.Since(start) != 40*time.Second {
			t.Fatal("replacement bypassed cooldown")
		}
	})
}

func TestStockPaginationFailureDoesNotReturnPartial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := fakeClient(t, DefaultWBStocksURL, func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return response(200, `{"data":{"items":[{"nmId":1,"chrtId":2,"warehouseId":-999999,"quantity":1}]}}`), nil
			}
			return response(403, ""), nil
		})
		report, err := c.stocks(t.Context(), DefaultWBStocksURL, &c.stockWBGate, 1)
		if !errors.Is(err, ErrUnauthorized) || report.Rows != nil || report.LoadedAt != "" || calls != 2 {
			t.Fatalf("partial report: %+v calls=%d err=%v", report, calls, err)
		}
	})
}

func TestSharedGateRetainsServerCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		c := &Client{Token: testAnalyticsToken("server-cooldown", 3, "old"), HTTP: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			r := response(429, "")
			r.Header.Set("X-Ratelimit-Retry", "600")
			return r, nil
		})}}
		if _, err := c.WBStocks(t.Context()); !errors.Is(err, ErrRateLimited) {
			t.Fatal(err)
		}
		replacement := &Client{Token: testAnalyticsToken("server-cooldown", 3, "new"), HTTP: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			t.Error("replacement bypassed server cooldown")
			return response(204, ""), nil
		})}}
		if _, err := replacement.WBStocks(t.Context()); !errors.Is(err, ErrRateLimited) || time.Since(start) != 0 {
			t.Fatalf("cooldown: %v elapsed=%s", err, time.Since(start))
		}
	})
}

func TestSellerGateIdentityIsNotPublicDigest(t *testing.T) {
	const method = "seller-privacy-test"
	client := &Client{Token: testAnalyticsToken("Synthetic-Seller", 3, "one")}
	gate := client.sharedGate(&client.analyticsGate, method)
	if _, ok := sellerGates.Load(sellerMethod{sha256.Sum256([]byte("synthetic-seller")), method}); ok {
		t.Fatal("seller gate can be looked up with a public digest")
	}
	replacement := &Client{Token: testAnalyticsToken("synthetic-seller", 3, "two")}
	if gate != replacement.sharedGate(&replacement.analyticsGate, method) {
		t.Fatal("a replacement token lost the seller cooldown")
	}
	opaque := &Client{Token: "opaque"}
	if opaque.sharedGate(&opaque.analyticsGate, method) != &opaque.analyticsGate {
		t.Fatal("an opaque token must keep its local gate")
	}
}
