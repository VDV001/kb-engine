package main

import (
	"encoding/json/v2"
	"testing"
)

func TestMarketsUnitEconomicsOffersCostWithoutAdvertising(t *testing.T) {
	t.Parallel()
	got, err := (&App{}).MarketsUnitEconomics(unitEconomicsInput{
		Price: "1250,50", Cost: "500", Logistics: "50,50",
		Commission: "15,2", Tax: "6", Advertising: "13,33",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		CostBeforeAds string `json:"costBeforeAds"`
		Profit        string `json:"profit"`
	}
	if err := json.Unmarshal(data, &view); err != nil {
		t.Fatal(err)
	}
	if view.CostBeforeAds != "815.61" || view.Profit != "268.20" {
		t.Fatalf("result = %s", data)
	}
}
