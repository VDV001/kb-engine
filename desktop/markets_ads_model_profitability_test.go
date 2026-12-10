package main

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// Use the Wails wire shape to exercise model allocation and legacy reports
// through the same input contract as the desktop form.
func TestMarketsOzonAdsProfitabilityModelCosts(t *testing.T) {
	for _, tt := range []struct {
		name, report, productProfit, campaignProfit string
		missing                                     domain.CPCProfitMissing
	}{
		{
			name: "direct and model costs across the campaign",
			report: `[
				{"sku":"101","spend":"600","sales":"2600","soldUnits":20,"costPerUnit":"100","modelAttributed":true,"modelSoldUnits":12,"modelCosts":"900"},
				{"sku":"102","spend":"200","sales":"900","soldUnits":5,"costPerUnit":"50"}
			]`,
			productProfit: "300.00", campaignProfit: "750.00",
		},
		{
			name:          "model-only sales need no direct unit cost",
			report:        `[{"sku":"101","spend":"600","sales":"2600","soldUnits":20,"modelAttributed":true,"modelSoldUnits":20,"modelCosts":"900"}]`,
			productProfit: "1100.00", campaignProfit: "1100.00",
		},
		{
			name:          "explicit zero is a known model expense",
			report:        `[{"sku":"101","spend":"600","sales":"2600","soldUnits":20,"costPerUnit":"100","modelAttributed":true,"modelSoldUnits":12,"modelCosts":"0"}]`,
			productProfit: "1200.00", campaignProfit: "1200.00",
		},
		{
			name:    "missing model expense does not reuse the direct unit cost",
			report:  `[{"sku":"101","spend":"600","sales":"2600","soldUnits":20,"costPerUnit":"100","modelAttributed":true,"modelSoldUnits":12}]`,
			missing: "model_cost",
		},
		{
			name:    "missing model units cannot be recovered from all sold units",
			report:  `[{"sku":"101","spend":"600","sales":"2600","soldUnits":20,"costPerUnit":"100","modelAttributed":true,"modelCosts":"900"}]`,
			missing: domain.CPCMissingAttribution,
		},
		{
			name:    "contradictory model units fail closed",
			report:  `[{"sku":"101","spend":"600","sales":"2600","soldUnits":20,"costPerUnit":"100","modelAttributed":true,"modelSoldUnits":21,"modelCosts":"900"}]`,
			missing: domain.CPCMissingAttribution,
		},
		{
			name: "campaign stays incomplete even with a complete selected SKU",
			report: `[
				{"sku":"101","spend":"200","sales":"900","soldUnits":5,"costPerUnit":"50"},
				{"sku":"102","spend":"600","sales":"2600","soldUnits":20,"costPerUnit":"100","modelAttributed":true,"modelSoldUnits":12}
			]`,
			productProfit: "450.00", missing: "model_cost",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var rows []adsProfitabilityInput
			if err := json.Unmarshal([]byte(tt.report), &rows); err != nil {
				t.Fatal(err)
			}
			got, err := (&App{}).MarketsOzonAdsProfitability(rows, "101")
			if err != nil || got.Product.ProfitAfterAds != tt.productProfit || got.Campaign.ProfitAfterAds != tt.campaignProfit || got.Campaign.Missing != tt.missing {
				t.Fatalf("got %+v, err %v", got, err)
			}
		})
	}
}

func TestOzonAdsSavesModelUnitBreakdown(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-model-profit"
	addAdsTestConnection(t, settings, id)
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		code, body := http.StatusOK, ""
		switch req.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign":
			body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"}]}`
		case "/api/client/statistics":
			body = `{"UUID":"fixture"}`
		case "/api/client/statistics/fixture":
			body = `{"state":"OK"}`
		case "/api/client/statistics/report":
			body = "SKU;Показы;Клики;Расход;Продано товаров;Продажи в продвижении, ₽;Продано товаров модели;Продажи в продвижении с заказов модели, ₽\n" +
				"101;300;120;600;8;1100;12;1500\n102;300;120;200;5;900;0;0\n"
		case "/api/client/campaign/42/v2/products", "/api/client/campaign/42/products/bids/competitive":
			code = http.StatusForbidden
		default:
			t.Errorf("unexpected request: %s", req.URL.Path)
			code = http.StatusNotFound
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	if _, err := settings.loadAdsReport(t.Context(), ep, id, "42", "2026-11-01", "2026-11-03", time.Now); err != nil {
		t.Fatal(err)
	}
	saved, err := settings.lastAdsReport(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Rows []struct {
			ModelAttributed bool    `json:"modelAttributed"`
			ModelSoldUnits  *uint64 `json:"modelSoldUnits"`
			SoldUnits       *uint64 `json:"soldUnits"`
			Sales           string  `json:"sales"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Rows) != 2 {
		t.Fatalf("report rows = %s", data)
	}
	row := report.Rows[0]
	if !row.ModelAttributed || row.ModelSoldUnits == nil || *row.ModelSoldUnits != 12 ||
		row.SoldUnits == nil || *row.SoldUnits != 20 || row.Sales != "2600.00" || report.Rows[1].ModelAttributed {
		t.Fatalf("report rows = %s", data)
	}
}

func TestOzonAdsDoesNotRestoreUnprovenModelRevenue(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-legacy-model-revenue"
	view := adsReportView{Rows: []adsProduct{
		{SKU: "101", ModelAttributed: true, ModelSoldUnits: new(uint64(12)), SoldUnits: new(uint64(20)), Sales: "1100.00", Spend: "600.00", ActualDRR: new(float64(54.55))},
		{SKU: "102", ModelAttributed: true, Sales: "1200.00", Spend: "200.00"},
	}}
	if err := settings.saveAdsReport(id, view); err != nil {
		t.Fatal(err)
	}
	cached, err := settings.lastAdsReport(id)
	if err != nil || cached == nil || len(cached.Rows) != 2 {
		t.Fatalf("cached report = %+v, err = %v", cached, err)
	}
	if row := cached.Rows[0]; row.Sales != "" || row.ActualDRR != nil || row.SoldUnits == nil || *row.SoldUnits != 20 {
		t.Fatalf("cached row with unproven combined revenue: %+v", row)
	}
	if row := cached.Rows[1]; row.Sales != "1200.00" || row.SoldUnits != nil {
		t.Fatalf("legacy row without combined units: %+v", row)
	}
}
