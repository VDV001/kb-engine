package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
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

func TestUnitEconomicsExcelSavesSelectedScenario(t *testing.T) {
	t.Parallel()
	const advertisingSource = "Кабинет «Зима» (ozads-snow) · Кампания «=1+2» (#42)"
	req := unitEconomicsExport{
		Product: unitEconomicsProduct{SKU: "00011", Name: "=1+2", Article: "T-11", Period: "01.11–07.11", From: "2026-11-01", To: "2026-11-07"},
		Fields:  unitEconomicsInput{Price: "100", Cost: "0", Logistics: "0", Commission: "100", Advertising: "0"},
		Sources: map[string]string{"price": "Вручную", "logistics": "Начисления Ozon за период", "advertising": advertisingSource},
	}
	path := filepath.Join(t.TempDir(), "расчет.xlsx")
	if err := writeUnitEconomicsExcel(path, req); err != nil {
		t.Fatal(err)
	}
	w, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	rows, err := w.GetRows("Юнит-экономика")
	if err != nil {
		t.Fatal(err)
	}
	find := func(label string) []string {
		t.Helper()
		for _, row := range rows {
			if len(row) > 0 && row[0] == label {
				return row
			}
		}
		t.Fatalf("missing %s in %v", label, rows)
		return nil
	}
	want := map[string][]string{
		"SKU":   {"SKU", "00011"},
		"Товар": {"Товар", "=1+2"},
		"Период исходных данных":  {"Период исходных данных", "01.11–07.11"},
		"Начало периода":          {"Начало периода", "2026-11-01"},
		"Конец периода":           {"Конец периода", "2026-11-07"},
		"Логистика":               {"Логистика", "0", "₽ за штуку", "Начисления Ozon за период"},
		"Реклама (ДРР)":           {"Реклама (ДРР)", "0", "% от цены", advertisingSource},
		"Последняя миля отдельно": {"Последняя миля отдельно", "", "₽ за штуку", "Нет данных, в расчете 0"},
		"ROI":                 {"ROI", "", "%", "себестоимость равна нулю"},
		"Цена безубыточности": {"Цена безубыточности", "", "₽ за штуку", "сумма процентных расходов составляет 100% или больше"},
	}
	for label, expected := range want {
		if got := find(label); !slices.Equal(got, expected) {
			t.Errorf("%s: got %q, want %q", label, got, expected)
		}
	}
	if value, err := w.GetCellFormula("Юнит-экономика", "B3"); err != nil || value != "" {
		t.Fatalf("product name must not be executable: %q %v", value, err)
	}
	if err := writeUnitEconomicsExcel(path, req); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("an existing workbook should be preserved: %v", err)
	}
}

func TestUnitEconomicsExcelKeepsLargeAmountsAsText(t *testing.T) {
	t.Parallel()
	const amount = "9007199254740992.50"
	if got := unitExcelValue(amount); got != amount {
		t.Fatalf("large amount should remain exact text: %v", got)
	}
	if got := unitExcelValue("0.00"); got != 0.0 {
		t.Fatalf("an explicit zero should remain numeric: %v", got)
	}
}

func TestMarketsUnitReturnReserve(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ logistics, want string }{
		{"101,15", "50.58"},
		{"1 000,01 ₽", "500.01"},
		{"200", "100"},
		{"0", "0"},
		{"", ""},
		{"-1", ""},
		{"1,005", ""},
		{"1e2", ""},
		{"92233720368547758.07", "46116860184273879.04"},
	} {
		if got := (&App{}).MarketsUnitReturnReserve(tc.logistics); got != tc.want {
			t.Errorf("reserve for %q = %q, want %q", tc.logistics, got, tc.want)
		}
	}
}
