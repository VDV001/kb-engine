package main

import (
	"strings"
	"testing"
)

func TestMarketsUnitEconomicsManualInput(t *testing.T) {
	t.Parallel()
	got, err := (&App{}).MarketsUnitEconomics(unitEconomicsInput{
		Price: "1 250,50", Cost: "500", Logistics: "50,50", Commission: "15,2", Tax: "6",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Profit != "434.89" || got.Margin != "34.78" {
		t.Fatalf("got %+v, want profit 434.89 and margin 34.78", got)
	}
}

func TestMarketsUnitEconomicsReportsInputErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   unitEconomicsInput
		want string
	}{
		{in: unitEconomicsInput{Price: "100"}, want: "себестоимость"},
		{in: unitEconomicsInput{Price: "0", Cost: "0"}, want: "цена"},
		{in: unitEconomicsInput{Price: "100", Cost: "0", Advertising: "NaN"}, want: "реклама"},
		{in: unitEconomicsInput{Price: "100", Cost: "0", Commission: "0,005"}, want: "комиссия"},
	} {
		_, err := (&App{}).MarketsUnitEconomics(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("input %+v: got %v, want %q", tc.in, err, tc.want)
		}
	}
}
