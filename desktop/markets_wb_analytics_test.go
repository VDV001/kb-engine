package main

import (
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/wildberries"
)

func TestWBForecastBaseline(t *testing.T) {
	row := wildberries.FunnelRow{Product: wildberries.FunnelProduct{NmID: 11}}
	row.Statistic.Selected.OrderCount = new(int64(14))
	rows := wbForecastRows([]wildberries.FunnelRow{row}, 7, 30)
	if len(rows) != 1 || *rows[0].OrdersPerDay != 2 || *rows[0].ForecastOrders != 60 || rows[0].BuyoutsPerDay != nil || rows[0].ForecastBuyouts != nil {
		t.Fatalf("unexpected baseline: %+v", rows)
	}
}

func TestWBStockPartialSources(t *testing.T) {
	client := &wildberries.Client{Token: "fixture", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case wildberries.DefaultWBStocksURL:
			return wbFixtureResponse(200, `{"data":{"items":[{"nmId":8,"chrtId":9,"warehouseId":-999999,"quantity":43}]}}`), nil
		case wildberries.DefaultSellerStocksURL:
			return wbFixtureResponse(403, ""), nil
		default:
			return wbFixtureResponse(400, ""), nil
		}
	})}}
	view := wbStocksFromClient(t.Context(), client, "fixture-account")
	if view.Account != "fixture-account" || view.FBW.Report == nil || len(view.FBW.Report.Rows) != 1 || view.FBW.Warning != "" || view.FBS.Report != nil || view.FBS.Warning == "" {
		t.Fatalf("unexpected result: %+v", view)
	}
}

func TestWBExactIdentifierDTO(t *testing.T) {
	var row wildberries.StockRow
	if err := json.Unmarshal([]byte(`{"nmId":9007199254740993,"chrtId":18446744073709551615,"warehouseId":-9007199254740993,"quantity":1}`), &row); err != nil {
		t.Fatal(err)
	}
	result := wbStockResult(wildberries.StockReport{Rows: []wildberries.StockRow{row}}, nil, false)
	body, err := json.Marshal(result.Report.Rows[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"nmId":"9007199254740993"`, `"chrtId":"18446744073709551615"`, `"warehouseId":"-9007199254740993"`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("missing %s: %s", want, body)
		}
	}
	rows := wbForecastRows([]wildberries.FunnelRow{{Product: wildberries.FunnelProduct{NmID: 9007199254740993}}}, 7, 30)
	if rows[0].NmID != "9007199254740993" {
		t.Fatalf("forecast ID: %v", rows[0].NmID)
	}
}
