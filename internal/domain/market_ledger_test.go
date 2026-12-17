package domain

import (
	"errors"
	"reflect"
	"testing"
)

func marketTestMovement(t *testing.T, id int64, kind, date, channel string, units, price int64) MarketMovement {
	t.Helper()
	return marketTestInput(t, id, MarketMovementInput{Kind: kind, Date: date, Product: "A", Channel: channel, Units: units, UnitPrice: price})
}

func TestMarketFIFOAcrossChannelsAndPeriod(t *testing.T) {
	movements := []MarketMovement{
		marketTestMovement(t, 1, "receipt", "2026-12-01", "", 1, 80000),
		marketTestMovement(t, 2, "receipt", "2026-12-03", "", 3, 100000),
		marketTestMovement(t, 3, "sale", "2026-12-05", "Ozon", 2, 150000),
		marketTestMovement(t, 4, "sale", "2026-12-06", "Wildberries", 1, 150000),
	}
	full, err := CalculateMarketLedger(movements, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Sales) != 2 || full.Sales[0].Cost != 180000 || full.Sales[1].Cost != 100000 || len(full.Sales[0].Allocations) != 2 {
		t.Fatalf("unexpected allocation: %+v", full.Sales)
	}
	view, err := CalculateMarketLedger(movements, "2026-12-06", "2026-12-06")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Sales) != 1 || view.Sales[0].Allocations[0].ReceiptID != 2 || len(view.Stock) != 1 || view.Stock[0].Units != 1 || view.Stock[0].Value != 100000 {
		t.Fatalf("unexpected period view: %+v", view)
	}
}

func TestMarketFIFORejectsFutureStockAndSupportsBackdatedReceipt(t *testing.T) {
	sale := marketTestMovement(t, 1, "sale", "2026-12-05", "Ozon", 2, 150000)
	late := marketTestMovement(t, 2, "receipt", "2026-12-06", "", 2, 40000)
	if _, err := CalculateMarketLedger([]MarketMovement{sale, late}, "", ""); !errors.Is(err, ErrMarketStock) {
		t.Fatalf("future stock must not cover sale; got %v", err)
	}
	early := marketTestMovement(t, 3, "receipt", "2026-12-04", "", 2, 40000)
	view, err := CalculateMarketLedger([]MarketMovement{sale, late, early}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if view.Sales[0].Cost != 80000 || view.Stock[0].Units != 2 || view.Stock[0].Value != 80000 {
		t.Fatalf("unexpected backdated result: %+v", view)
	}
}

func TestImportedMarketFIFOKeepsUnknownUnitsThroughReturnAndResale(t *testing.T) {
	receipt := marketTestMovement(t, 1, "receipt", "2026-12-01", "", 1, 400)
	sale, err := NewImportedMarketMovement(2, MarketMovementInput{Kind: "sale", Date: "2026-12-02", Product: "A", Channel: "Ozon", Units: 2, UnitPrice: 1000})
	if err != nil {
		t.Fatal(err)
	}
	returned := marketTestInput(t, 3, MarketMovementInput{Kind: "return", Date: "2026-12-03", Product: "A", Units: 2, OriginalSaleID: 2, RestockDisposition: "sellable"})
	resale := marketTestMovement(t, 4, "sale", "2026-12-04", "Wildberries", 2, 1000)
	view, err := CalculateMarketLedger([]MarketMovement{resale, returned, *sale, receipt}, "2026-12-03", "")
	if err != nil {
		t.Fatal(err)
	}
	if view.Returns[0].UnknownCostUnits != 1 || view.Returns[0].OriginalCost != 400 || view.Sales[0].UnknownCostUnits != 1 || view.Sales[0].Cost != 400 {
		t.Fatalf("unknown cost lost during return and resale: %+v", view)
	}
	backdated := marketTestMovement(t, 5, "receipt", "2026-12-01", "", 1, 650)
	view, err = CalculateMarketLedger([]MarketMovement{resale, returned, *sale, receipt, backdated}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, sale := range view.Sales {
		if sale.UnknownCostUnits != 0 || sale.Cost != 1050 {
			t.Fatalf("backdated receipt did not resolve cost: %+v", sale)
		}
	}
}

func TestImportedMarketFIFOMatchesReceiptAddedOnSaleDate(t *testing.T) {
	sale, err := NewImportedMarketMovement(1, MarketMovementInput{Kind: "sale", Date: "2026-12-03", Product: "A", Channel: "Ozon", Units: 1, UnitPrice: 1000})
	if err != nil {
		t.Fatal(err)
	}
	receipt := marketTestMovement(t, 2, "receipt", "2026-12-03", "", 1, 400)
	returned := marketTestInput(t, 3, MarketMovementInput{Kind: "return", Date: "2026-12-04", Product: "A", Units: 1, OriginalSaleID: 1, RestockDisposition: "sellable"})
	view, err := CalculateMarketLedger([]MarketMovement{*sale, receipt, returned}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if view.Sales[0].Cost != 400 || view.Returns[0].OriginalCost != 400 || view.Stock[0].Units != 1 || view.Stock[0].Value != 400 {
		t.Fatalf("same-day receipt did not resolve FIFO: %+v", view)
	}
}

func TestMarketMovementRejectsUnrealizableAmountsAndExpenseOnReceipt(t *testing.T) {
	for _, in := range []MarketMovementInput{
		{Kind: "receipt", Date: "2026-12-01", Product: "A", Units: 1, UnitPrice: 1, Commission: 1},
		{Kind: "sale", Date: "2026-12-01", Product: "A", Channel: "Ozon", Units: 0, UnitPrice: 100},
		{Kind: "sale", Date: "2026-02-30", Product: "A", Channel: "Ozon", Units: 1, UnitPrice: 100},
		{Kind: "sale", Date: "2026-12-01", Product: "A", Channel: "Other", Units: 1, UnitPrice: 100},
	} {
		if _, err := NewMarketMovement(1, in); !errors.Is(err, ErrMarketMovement) {
			t.Fatalf("accepted %+v; err=%v", in, err)
		}
	}
}

func TestMarketLedgerPreservesExportPrecision(t *testing.T) {
	if _, err := NewMarketMovement(1, MarketMovementInput{Kind: "receipt", Date: "2026-12-01", Product: "A\x00B", Units: 1, UnitPrice: 100}); !errors.Is(err, ErrMarketMovement) {
		t.Fatalf("accepted product containing NUL: %v", err)
	}
	high := marketTestMovement(t, 1, "receipt", "2026-12-01", "", 1_000_000, 1_000_000_000)
	if _, err := CalculateMarketLedger([]MarketMovement{high}, "", ""); err == nil {
		t.Fatal("accepted amount beyond shared report precision")
	}
}

func marketTestInput(t *testing.T, id int64, in MarketMovementInput) MarketMovement {
	t.Helper()
	m, err := NewMarketMovement(id, in)
	if err != nil {
		t.Fatal(err)
	}
	return *m
}

func TestMarketWarehouseFIFO(t *testing.T) {
	west := marketTestInput(t, 1, MarketMovementInput{Kind: "receipt", Date: "2026-12-01", Product: "A", Warehouse: " west ", Units: 2, UnitPrice: 400})
	shared := marketTestMovement(t, 2, "receipt", "2026-12-01", "", 2, 650)
	ozon := marketTestInput(t, 3, MarketMovementInput{Kind: "sale", Date: "2026-12-01", Product: "A", Warehouse: "shared", Channel: "Ozon", Units: 1, UnitPrice: 1000})
	wb := marketTestMovement(t, 4, "sale", "2026-12-01", "Wildberries", 1, 1000)
	view, err := CalculateMarketLedger([]MarketMovement{wb, ozon, west, shared}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Sales) != 2 || view.Sales[0].Cost != 650 || view.Sales[1].Cost != 650 ||
		view.Sales[0].Allocations[0].ReceiptID != 2 || view.Sales[1].Allocations[0].ReceiptID != 2 ||
		view.Sales[1].Warehouse != "shared" {
		t.Fatalf("unexpected shared FIFO: %+v", view.Sales)
	}
	if len(view.Stock) != 2 || view.Stock[0] != (MarketStock{Product: "A", Warehouse: "shared"}) ||
		view.Stock[1] != (MarketStock{Product: "A", Warehouse: "west", Units: 2, Value: 800}) {
		t.Fatalf("unexpected stock: %+v", view.Stock)
	}
	extra := marketTestMovement(t, 5, "sale", "2026-12-01", "Ozon", 1, 1000)
	if _, err := CalculateMarketLedger([]MarketMovement{west, shared, ozon, wb, extra}, "", ""); !errors.Is(err, ErrMarketStock) {
		t.Fatalf("stock from another warehouse covered a sale: %v", err)
	}
}

func TestMarketLinkedReturnsReplay(t *testing.T) {
	first := marketTestMovement(t, 1, "receipt", "2026-12-01", "", 1, 401)
	second := marketTestMovement(t, 2, "receipt", "2026-12-01", "", 3, 653)
	sale := marketTestInput(t, 3, MarketMovementInput{Kind: "sale", Date: "2026-12-02", Product: "A", Channel: "Ozon", Units: 3, UnitPrice: 1001, Commission: 31, Logistics: 23, Advertising: 17})
	restocked := marketTestInput(t, 4, MarketMovementInput{Kind: "return", Date: "2026-12-04", Product: "A", Units: 2, OriginalSaleID: 3, RestockDisposition: "sellable"})
	discarded := marketTestInput(t, 5, MarketMovementInput{Kind: "return", Date: "2026-12-04", Product: "A", Units: 1, OriginalSaleID: 3, RestockDisposition: "unsellable"})
	resale := marketTestMovement(t, 6, "sale", "2026-12-05", "Wildberries", 2, 1000)
	input := []MarketMovement{resale, discarded, restocked, sale, second, first}

	before, err := CalculateMarketLedger(input, "", "2026-12-03")
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Returns) != 0 || len(before.Stock) != 1 || before.Stock[0].Units != 1 || before.Stock[0].Value != 653 {
		t.Fatalf("unexpected pre-return view: %+v", before)
	}
	view, err := CalculateMarketLedger(input, "2026-12-04", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Returns) != 2 || len(view.Sales) != 1 || view.Sales[0].Cost != 1054 ||
		view.Sales[0].Allocations[0].ReceiptID != 2 || len(view.Stock) != 1 || view.Stock[0].Value != 653 {
		t.Fatalf("unexpected return replay: %+v", view)
	}
	a, b := view.Returns[0], view.Returns[1]
	if a.Channel != "Ozon" || a.OriginalSaleID != 3 || a.Revenue != -2002 || a.OriginalCost != 1054 || a.Cost != -1054 || a.Profit != -948 ||
		len(a.Allocations) != 2 || a.Allocations[0].ReceiptID != 1 || a.Allocations[1].ReceiptID != 2 ||
		b.Revenue != -1001 || b.OriginalCost != 653 || b.Cost != 0 || b.Profit != -1001 ||
		len(b.Allocations) != 1 || b.Allocations[0].ReceiptID != 2 {
		t.Fatalf("unexpected return accounting: %+v", view.Returns)
	}
	if before.Sales[0].Profit+a.Profit+b.Profit != -724 {
		t.Fatalf("return accounting lost fees or unsellable cost: sale=%+v returns=%+v", before.Sales, view.Returns)
	}
	over := marketTestInput(t, 7, MarketMovementInput{Kind: "return", Date: "2026-12-06", Product: "A", Units: 1, OriginalSaleID: 3, RestockDisposition: "sellable"})
	if _, err := CalculateMarketLedger(append(input, over), "2026-12-06", ""); !errors.Is(err, ErrMarketMovement) {
		t.Fatalf("return exceeded cumulatively sold units: %v", err)
	}
}

func TestMarketReturnRejectsUnrelatedSale(t *testing.T) {
	receipt := marketTestMovement(t, 1, "receipt", "2026-12-01", "", 2, 400)
	sale := marketTestMovement(t, 4, "sale", "2026-12-02", "Ozon", 2, 1000)
	for _, tc := range []struct {
		name                        string
		id                          int64
		date                        string
		sale                        int64
		product, warehouse, channel string
	}{
		{name: "unknown", id: 5, date: "2026-12-03", sale: 2, product: "A"},
		{name: "receipt", id: 5, date: "2026-12-03", sale: 1, product: "A"},
		{name: "later date", id: 5, date: "2026-12-01", sale: 4, product: "A"},
		{name: "later same-day ID", id: 3, date: "2026-12-02", sale: 4, product: "A"},
		{name: "other product", id: 5, date: "2026-12-03", sale: 4, product: "B"},
		{name: "other warehouse", id: 5, date: "2026-12-03", sale: 4, product: "A", warehouse: "west"},
		{name: "other channel", id: 5, date: "2026-12-03", sale: 4, product: "A", channel: "Wildberries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			back := marketTestInput(t, tc.id, MarketMovementInput{Kind: "return", Date: tc.date, Product: tc.product, Units: 1, Warehouse: tc.warehouse, Channel: tc.channel, OriginalSaleID: tc.sale, RestockDisposition: "sellable"})
			if _, err := CalculateMarketLedger([]MarketMovement{sale, back, receipt}, "", ""); !errors.Is(err, ErrMarketMovement) {
				t.Fatalf("accepted unrelated return: %v", err)
			}
		})
	}
}

func TestMarketBackdatedReceiptReplaysRelatedReturn(t *testing.T) {
	receipt := marketTestInput(t, 1, MarketMovementInput{Kind: "receipt", Date: "2026-12-02", Product: "A", Warehouse: "west", Units: 1, UnitPrice: 653})
	sale := marketTestInput(t, 2, MarketMovementInput{Kind: "sale", Date: "2026-12-03", Product: "A", Warehouse: "west", Channel: "Ozon", Units: 1, UnitPrice: 1001})
	back := marketTestInput(t, 3, MarketMovementInput{Kind: "return", Date: "2026-12-04", Product: "A", Warehouse: "west", Units: 1, OriginalSaleID: 2, RestockDisposition: "sellable"})
	earlier := marketTestInput(t, 4, MarketMovementInput{Kind: "receipt", Date: "2026-12-01", Product: "A", Warehouse: "west", Units: 1, UnitPrice: 401})
	shared := marketTestMovement(t, 5, "receipt", "2026-12-01", "", 1, 777)
	before, err := CalculateMarketLedger([]MarketMovement{receipt, sale, back, shared}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	after, err := CalculateMarketLedger([]MarketMovement{earlier, back, sale, receipt, shared}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if before.Returns[0].OriginalCost != 653 || after.Returns[0].OriginalCost != 401 ||
		after.Returns[0].Allocations[0].ReceiptID != 4 || before.Stock[0] != after.Stock[0] ||
		after.Stock[1] != (MarketStock{Product: "A", Warehouse: "west", Units: 2, Value: 1054}) {
		t.Fatalf("unexpected backdated replay: before=%+v after=%+v", before, after)
	}
	replayed, err := CalculateMarketLedger([]MarketMovement{receipt, sale, back, earlier, shared}, "", "")
	if err != nil || !reflect.DeepEqual(after, replayed) {
		t.Fatalf("replay differs for the same movements: %+v, err=%v", replayed, err)
	}
}

func TestMarketMovementValidatesReturnAndWarehouseFields(t *testing.T) {
	for _, in := range []MarketMovementInput{
		{Kind: "receipt", Warehouse: "west\x00"},
		{Kind: "receipt", Warehouse: "\xff"},
		{Kind: "receipt", Warehouse: "warehouse-identity-that-is-longer-than-the-eighty-byte-limit-for-warehouse-identity"},
		{Kind: "receipt", OriginalSaleID: 1},
		{Kind: "sale", Channel: "Ozon", RestockDisposition: "sellable"},
		{Kind: "return", RestockDisposition: "sellable"},
		{Kind: "return", OriginalSaleID: 1},
		{Kind: "return", OriginalSaleID: 1, RestockDisposition: "pending"},
		{Kind: "return", OriginalSaleID: 1, RestockDisposition: "sellable", UnitPrice: 5},
	} {
		in.Date, in.Product, in.Units = "2026-12-03", "A", 1
		if _, err := NewMarketMovement(2, in); !errors.Is(err, ErrMarketMovement) {
			t.Errorf("accepted %+v; err=%v", in, err)
		}
	}
}

func TestMarketReturnedCostPreservesExportPrecision(t *testing.T) {
	receipt := marketTestMovement(t, 1, "receipt", "2026-12-01", "", 100_000, 1_000_000_000)
	sale := marketTestMovement(t, 2, "sale", "2026-12-02", "Ozon", 100_000, 0)
	back := marketTestInput(t, 3, MarketMovementInput{Kind: "return", Date: "2026-12-03", Product: "A", Units: 100_000, OriginalSaleID: 2, RestockDisposition: "sellable"})
	resale := marketTestMovement(t, 4, "sale", "2026-12-04", "Ozon", 100_000, 0)
	if _, err := CalculateMarketLedger([]MarketMovement{receipt, sale, back, resale}, "", ""); !errors.Is(err, ErrMarketReportLimit) {
		t.Fatalf("accepted repeated cost beyond the report precision limit: %v", err)
	}
}
