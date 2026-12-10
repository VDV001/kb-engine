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

func TestMarketsOzonAdsProfitabilityPreservesFractionalBid(t *testing.T) {
	for _, tc := range []struct {
		bid, current string
		action       domain.CPCBidAction
	}{
		{"10.99", "10.99", domain.CPCBidKeep},
		{"10.9995", "10.9995", domain.CPCBidKeep},
		{"16.829999", "16.829999", domain.CPCBidKeep},
		{"16.830000", "16.83", domain.CPCBidKeep},
		{"16.830001", "16.830001", domain.CPCBidLower},
		{"0.000001", "0.000001", domain.CPCBidKeep},
		{"", "", domain.CPCBidMissingBid},
		{"16.8300001", "", domain.CPCBidMissingBid},
		{"-0.000001", "", domain.CPCBidMissingBid},
		{"16.83foo", "", domain.CPCBidMissingBid},
	} {
		t.Run(tc.bid, func(t *testing.T) {
			row := adsProfitabilityInput{
				SKU: "1200", Spend: "1500", Sales: "6000.11", SoldUnits: new(uint64(20)),
				CostPerUnit: "200", Clicks: 101, CurrentBid: tc.bid,
			}
			got, err := (&App{}).MarketsOzonAdsProfitability([]adsProfitabilityInput{row}, row.SKU)
			if err != nil || got.Bid.Current != tc.current || got.Bid.Action != tc.action {
				t.Fatalf("bid = %+v, error = %v", got.Bid, err)
			}
			if tc.action != domain.CPCBidMissingBid && got.Bid.BreakEven != "19.80" {
				t.Fatalf("break-even = %q", got.Bid.BreakEven)
			}
		})
	}
}
