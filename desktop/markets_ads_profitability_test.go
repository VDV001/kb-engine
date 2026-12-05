package main

import (
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestMarketsOzonAdsProfitabilityReportsKnownAndUnknownTotals(t *testing.T) {
	rows := []adsProfitabilityInput{
		{SKU: "10", Spend: "60", Sales: "500", SoldUnits: new(uint64(3)), CostPerUnit: "100,00"},
		{SKU: "20", Spend: "40", Sales: "", SoldUnits: nil},
	}
	got, err := (&App{}).MarketsOzonAdsProfitability(rows, "10")
	if err != nil || got.Product.Outcome != domain.CPCRecoups || got.Product.ProfitAfterAds != "140.00" ||
		got.Campaign.Outcome != domain.CPCInsufficient || got.Campaign.Spend != "100.00" || got.Campaign.ProfitAfterAds != "" {
		t.Fatalf("result = %+v, error = %v", got, err)
	}
	rows[0].CostPerUnit = ""
	got, err = (&App{}).MarketsOzonAdsProfitability(rows, "10")
	if err != nil || got.Product.Missing != domain.CPCMissingCost || got.Product.ProfitAfterAds != "" {
		t.Fatalf("missing costs = %+v, error = %v", got, err)
	}
}

func TestMarketsOzonAdsProfitabilityRejectsDuplicateSKU(t *testing.T) {
	row := adsProfitabilityInput{SKU: "10", Spend: "100", Sales: "0", SoldUnits: new(uint64(0))}
	if _, err := (&App{}).MarketsOzonAdsProfitability([]adsProfitabilityInput{row, row}, "10"); err == nil {
		t.Fatal("duplicate SKU was accepted")
	}
}

func TestMarketsOzonAdsProfitabilityReturnsBidAdviceForSelectedSKU(t *testing.T) {
	rows := []adsProfitabilityInput{
		{SKU: "10", Spend: "1500", Sales: "6000,11", SoldUnits: new(uint64(20)), CostPerUnit: "200", Clicks: 101, CurrentBid: "20"},
		{SKU: "20", Spend: "40", Sales: "", SoldUnits: nil, Clicks: 500, CurrentBid: "1"},
	}
	got, err := (&App{}).MarketsOzonAdsProfitability(rows, "10")
	if err != nil || got.Bid.Action != domain.CPCBidLower || got.Bid.Current != "20.00" ||
		got.Bid.BreakEven != "19.80" || got.Bid.Lower != "13.86" || got.Bid.Upper != "16.83" {
		t.Fatalf("bid advice = %+v, error = %v", got.Bid, err)
	}
	rows[0].Clicks = 99
	got, err = (&App{}).MarketsOzonAdsProfitability(rows, "10")
	if err != nil || got.Bid.Action != domain.CPCBidLowSample || got.Bid.BreakEven != "" ||
		got.Bid.Lower != "" || got.Bid.Upper != "" {
		t.Fatalf("low sample = %+v, error = %v", got.Bid, err)
	}
}
