package main

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/daniil/kb-engine/internal/adapter/marketledger"
	"github.com/daniil/kb-engine/internal/adapter/wildberries"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

func TestWildberriesConnectionAndOrderView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, tokens, _ := newServerSettings(t)
		clientHTTP := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body struct {
				Pagination struct {
					Limit  int `json:"limit"`
					Offset int `json:"offset"`
				} `json:"pagination"`
			}
			data, err := io.ReadAll(r.Body)
			if err != nil || json.Unmarshal(data, &body) != nil {
				t.Fatal("request body")
			}
			if r.Header.Get("Authorization") != "synthetic-token" {
				return wbFixtureResponse(401, "synthetic-marker"), nil
			}
			rows := "[]"
			if body.Pagination.Offset == 0 {
				rows = `[{"nmId":123,"srid":"order-a","createdAt":"2026-12-10T10:00:00+03:00","updatedAt":"2026-12-11T10:00:00+03:00","status":"buyout","sellerPrice":100.01}]`
			}
			return wbFixtureResponse(200, `{"data":{"snapshotTime":"2026-12-12T10:00:00+03:00","currency":"RUB","orders":`+rows+`}}`), nil
		})}
		ep := checkEndpoints{WBAnalytics: "https://wb.invalid/orders", HTTP: clientHTTP}
		if _, err := s.addWildberries(t.Context(), ep, "WB", "bad"); err == nil || strings.Contains(err.Error(), "synthetic-marker") {
			t.Fatalf("bad token: %v", err)
		}
		if len(tokens.m) != 0 || len(s.snapshot().cfg.Connections) != 0 {
			t.Fatal("failed connection left a token")
		}
		row, err := s.addWildberries(t.Context(), ep, "WB", "synthetic-token")
		if err != nil || !row.OK || row.Kind != "wildberries" || tokens.m[connKeyAccount(row.ID)] != "synthetic-token" {
			t.Fatalf("connection: %+v %v", row, err)
		}
		if _, err := s.addWildberries(t.Context(), ep, "Duplicate", "synthetic-token"); err == nil {
			t.Fatal("duplicate token accepted")
		}
		c, err := s.wbCabinet(row.ID, ep)
		if err != nil {
			t.Fatal(err)
		}
		same, err := s.wbCabinet(row.ID, ep)
		if err != nil || same != c {
			t.Fatal("rate gate not shared")
		}
		from, to, _ := wbDates("2026-12-10", "2026-12-12")
		report, err := c.Orders(t.Context(), from, to)
		if err != nil {
			t.Fatal(err)
		}
		view, err := wbShopFromOrders(row.ID, "2026-12-10", "2026-12-12", report)
		if err != nil || view.Buyouts != 1 || view.OrderedValue != "100.01" || view.BuyoutValue != "100.01" || len(view.Rows) != 1 || view.Rows[0].SKU != "123" {
			t.Fatalf("order view: %+v %v", view, err)
		}
	})
}

func wbFixtureResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestWildberriesFinancialRefreshFromTwoFakeEndpoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bad := false
		httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "synthetic-token" {
				t.Fatal("wrong test token")
			}
			var body struct {
				RRDID  int64 `json:"rrdId"`
				Offset int   `json:"offset"`
			}
			data, err := io.ReadAll(r.Body)
			if err != nil || json.Unmarshal(data, &body) != nil {
				t.Fatal("request body")
			}
			switch r.URL.Path {
			case "/detailed":
				if body.RRDID != 0 {
					return wbFixtureResponse(204, ""), nil
				}
				return wbFixtureResponse(200, `[{"rrdId":1,"reportId":11,"currency":"RUB","nmId":22,"docTypeName":"Продажа","sellerOperName":"Продажа","quantity":1,"retailAmount":"1000.00","forPay":"800.00","vw":"166.67","vwNds":"33.33","deliveryService":"70.00","rrDate":"2026-12-07"}]`), nil
			case "/list":
				if body.Offset != 0 {
					return wbFixtureResponse(204, ""), nil
				}
				bank := "730.00"
				if bad {
					bank = "731.00"
				}
				return wbFixtureResponse(200, `[{"reportId":11,"reportType":1,"currency":"RUB","dateFrom":"2026-12-07","dateTo":"2026-12-13","createDate":"2026-12-14","forPaySum":"800.00","retailAmountSum":"1000.00","bankPaymentSum":"`+bank+`"}]`), nil
			default:
				t.Fatal("unexpected endpoint")
			}
			return nil, errors.New("unexpected")
		})}
		c := &wildberries.Client{Token: "synthetic-token", HTTP: httpClient, FinanceURL: "https://wb.invalid/detailed", FinanceControlsURL: "https://wb.invalid/list"}
		a := &App{marketLedger: marketledger.NewDesk(filepath.Join(t.TempDir(), "wb.json"))}
		from, to := "2026-12-07", "2026-12-13"
		first, last, err := wbDates(from, to)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := a.refreshWBStatement(t.Context(), c, "test-wb", from, to, first, last)
		if err != nil || !snapshot.Confirmed || snapshot.Totals.BankPayment != "730.00" || snapshot.Products[0].PerUnit != "730.00" {
			t.Fatalf("snapshot: %+v / %v", snapshot, err)
		}
		bad = true
		if _, err := a.refreshWBStatement(t.Context(), c, "test-wb", from, to, first, last); !errors.Is(err, usecase.ErrWBReconciliation) {
			t.Fatalf("different independent total accepted: %v", err)
		}
		lastGood, err := a.marketLedger.WBStatement("test-wb", from, to)
		if err != nil || lastGood.Totals.BankPayment != "730.00" || lastGood.CheckedAt != snapshot.CheckedAt {
			t.Fatalf("last good snapshot: %+v %v", lastGood, err)
		}
	})
}
