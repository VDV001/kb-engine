package main

import (
	"os"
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
		{in: unitEconomicsInput{Price: "1000", Cost: "350", Logistics: "100.-1"}, want: "логистика"},
	} {
		_, err := (&App{}).MarketsUnitEconomics(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("input %+v: got %v, want %q", tc.in, err, tc.want)
		}
	}
}

func TestMarketsUnitEconomicsUsesMarketsAppearance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"frontend/app.js", []string{`["mk-unit", "Маркеты: юнит-экономика"`, `class="btn mk-main" type="submit"`}},
		{"frontend/style.css", []string{`body:not(.no-mk-unit) .sh-unit output:not(:empty)`, `var(--mk1), var(--mk2), var(--mk3)`}},
	} {
		data, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.want {
			if !strings.Contains(string(data), want) {
				t.Errorf("%s: missing %s", tc.path, want)
			}
		}
	}
}

func TestMarketsUnitEconomicsOutcomeMetrics(t *testing.T) {
	t.Parallel()
	app := &App{}
	got, err := app.MarketsUnitEconomics(unitEconomicsInput{
		Price: "0,05", Cost: "0,01", Commission: "40", Acquiring: "40",
	})
	if err != nil || got.ROI != "0.00" || got.BreakEven != "0.05" {
		t.Fatalf("zero ROI with a real cost and a rounded threshold: %+v %v", got, err)
	}
	got, err = app.MarketsUnitEconomics(unitEconomicsInput{Price: "100", Cost: "0", Commission: "100"})
	if err != nil || got.ROI != "" || got.ROIUnavailable == "" || got.BreakEven != "" || got.BreakEvenReason == "" {
		t.Fatalf("unavailable metrics should include explanations: %+v %v", got, err)
	}
}
