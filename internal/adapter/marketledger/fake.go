package marketledger

import (
	"context"
	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
	"strconv"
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

func fakeBatches(mode string) []usecase.SourceBatch {
	rows := fakeRecords()
	// Independent control totals supplied by the simulated platform reports.
	oz := usecase.SourceBatch{SourceStatus: usecase.SourceStatus{Platform: "Ozon", Account: "demo-ozon", From: "2026-12-05", To: "2026-12-07", AsOf: "2026-12-08", Expected: 2, ExpectedExpenses: 99000}}
	wb := usecase.SourceBatch{SourceStatus: usecase.SourceStatus{Platform: "Wildberries", Account: "demo-wb", From: "2026-12-05", To: "2026-12-07", AsOf: "2026-12-08", Expected: 1, ExpectedExpenses: 30000}}
	for _, row := range rows {
		if row.Source == nil {
			continue
		}
		row.Version = 1
		row.AccruedOn = "2026-12-08"
		row.PaidOn = "2026-12-10"
		if mode != "initial" {
			if row.ExternalKey == "demo:OZ-001" {
				row.Version = 2
				row.Input.Advertising = 12000
			}
			if row.ExternalKey == "demo:WB-001" {
				row.Version = 2
				row.Input.Logistics = 1000
			}
		}
		if row.Source.Platform == "Ozon" {
			oz.Rows = append(oz.Rows, row)
		} else {
			wb.Rows = append(wb.Rows, row)
		}
	}
	if mode != "initial" {
		oz.AsOf = "2026-12-09"
		oz.ExpectedExpenses = 96000
		wb.AsOf = "2026-12-09"
		wb.ExpectedExpenses = 26000
	}
	return []usecase.SourceBatch{oz, wb}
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
			rows = append(rows, usecase.Record{ExternalKey: "demo:" + sale.ID, Version: 1, AccruedOn: "2026-12-08", PaidOn: "2026-12-10", Source: &usecase.ExternalSKU{Platform: market.name, Account: "demo-" + market.feed, SKU: sale.SKU}, Input: domain.MarketMovementInput{Kind: "sale", Date: sale.Date, Product: catalog[sale.SKU], Channel: market.name, Units: sale.Units, UnitPrice: sale.UnitPrice, Commission: sale.Commission, Logistics: sale.Logistics, Advertising: sale.Advertising}})
		}
	}
	return rows
}

type fakeFeed struct{ mode string }

func (f fakeFeed) Page(ctx context.Context, s usecase.SourceStatus, cursor string) (usecase.SourcePage, error) {
	if err := ctx.Err(); err != nil {
		return usecase.SourcePage{}, err
	}
	index := 0
	if cursor != "" {
		var err error
		index, err = strconv.Atoi(cursor)
		if err != nil || index < 0 {
			return usecase.SourcePage{}, usecase.ErrSourceBatch
		}
	}
	if f.mode == "gap" && s.Platform == "Ozon" && index == 1 {
		return usecase.SourcePage{}, usecase.ErrFeedUnavailable
	}
	for _, batch := range fakeBatches(f.mode) {
		if batch.Account != s.Account {
			continue
		}
		if index >= len(batch.Rows) {
			return usecase.SourcePage{}, usecase.ErrSourceBatch
		}
		next := ""
		if index+1 < len(batch.Rows) {
			next = strconv.Itoa(index + 1)
		}
		return usecase.SourcePage{Rows: batch.Rows[index : index+1], Next: next}, nil
	}
	return usecase.SourcePage{}, usecase.ErrSourceBatch
}
