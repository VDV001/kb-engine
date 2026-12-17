package domain

import (
	"errors"
	"testing"
)

func marketTestMovement(t *testing.T, id int64, kind, date, channel string, units, price int64) MarketMovement {
	t.Helper()
	m, err := NewMarketMovement(id, MarketMovementInput{Kind: kind, Date: date, Product: "A", Channel: channel, Units: units, UnitPrice: price})
	if err != nil {
		t.Fatal(err)
	}
	return *m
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
