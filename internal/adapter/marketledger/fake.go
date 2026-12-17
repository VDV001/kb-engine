package marketledger

import (
	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type fakeSale struct {
	ID          string `json:"id"`
	SKU         string `json:"sku"`
	Date        string `json:"date"`
	Units       int64  `json:"units"`
	UnitPrice   int64  `json:"unitPrice"`
	Commission  int64  `json:"commission"`
	Logistics   int64  `json:"logistics"`
	Advertising int64  `json:"advertising"`
}

func fakeSales(platform string) []fakeSale {
	if platform == "ozon" {
		return []fakeSale{
			{ID: "OZ-001", SKU: "OZ-A1", Date: "2026-12-05", Units: 2, UnitPrice: 150000, Commission: 30000, Logistics: 10000, Advertising: 15000},
			{ID: "OZ-002", SKU: "OZ-B1", Date: "2026-12-07", Units: 2, UnitPrice: 120000, Commission: 24000, Logistics: 12000, Advertising: 8000},
		}
	}
	return []fakeSale{{ID: "WB-001", SKU: "WB-791", Date: "2026-12-06", Units: 1, UnitPrice: 150000, Commission: 15000, Logistics: 5000, Advertising: 10000}}
}

func fakeBindings() []usecase.Binding {
	return []usecase.Binding{
		{ExternalSKU: usecase.ExternalSKU{Platform: "Ozon", Account: "demo-ozon", SKU: "OZ-A1"}, Product: "A"},
		{ExternalSKU: usecase.ExternalSKU{Platform: "Ozon", Account: "demo-ozon", SKU: "OZ-B1"}, Product: "B"},
		{ExternalSKU: usecase.ExternalSKU{Platform: "Wildberries", Account: "demo-wb", SKU: "WB-791"}, Product: "A"},
	}
}

func fakeRecords() []usecase.Record {
	rows := []usecase.Record{
		{ExternalKey: "demo:receipt:1", Input: domain.MarketMovementInput{Kind: "receipt", Date: "2026-12-01", Product: "A", Units: 1, UnitPrice: 80000}},
		{ExternalKey: "demo:receipt:2", Input: domain.MarketMovementInput{Kind: "receipt", Date: "2026-12-03", Product: "A", Units: 3, UnitPrice: 100000}},
		{ExternalKey: "demo:receipt:3", Input: domain.MarketMovementInput{Kind: "receipt", Date: "2026-12-04", Product: "B", Units: 5, UnitPrice: 60000}},
	}
	catalog := map[string]string{"OZ-A1": "A", "WB-791": "A", "OZ-B1": "B"}
	for _, market := range []struct{ feed, name string }{{"ozon", "Ozon"}, {"wb", "Wildberries"}} {
		for _, sale := range fakeSales(market.feed) {
			rows = append(rows, usecase.Record{ExternalKey: "demo:" + sale.ID, Source: &usecase.ExternalSKU{Platform: market.name, Account: "demo-" + market.feed, SKU: sale.SKU}, Input: domain.MarketMovementInput{Kind: "sale", Date: sale.Date, Product: catalog[sale.SKU], Channel: market.name, Units: sale.Units, UnitPrice: sale.UnitPrice, Commission: sale.Commission, Logistics: sale.Logistics, Advertising: sale.Advertising}})
		}
	}
	return rows
}
