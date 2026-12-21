package markets_test

import (
	"testing"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestUnitSheet(t *testing.T) {
	header := []string{"Артикул Ozon", "Артикул продавца", "SKU", "Себестоимость, ₽", "Ваша цена", "Цена для покупателя в России, ₽"}
	item := []string{"123", "0042", "101", "230,17", "1050", "899.03"}
	rows := [][]string{{"Цены на товары"}, header, item, {"0042", "other", "102", "2", "1", "1"}}
	got, err := markets.ReadUnitSheet(rows, "0042", "101")
	if err != nil || got.Cost != "230.17" || got.SitePrice != "899.03" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range [][][]string{
		{header, item, item},
		{header, {"123", "0042", "303", "100", "500", "400"}},
		{header, {"123", "0042", "101", "-5", "500", "400"}},
		{{"Артикул Ozon", "Цена"}, {"0042", "100"}},
		{{"Артикул", "Ваша цена"}, {"0042", "100"}},
		{{"Артикул", "Себестоимость", "Себестоимость"}, {"0042", "100", "200"}},
	} {
		if _, err := markets.ReadUnitSheet(bad, "0042", "101"); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	got, err = markets.ReadUnitSheet([][]string{{"Артикул", "Себестоимость"}, {"0042", "0"}}, "0042", "101")
	if err != nil || got.Cost != "0.00" || got.SitePrice != "" {
		t.Fatal("zero is not absent")
	}
}

func TestUnitSheetRealizationPrice(t *testing.T) {
	rows := [][]string{
		{"Артикул", "SKU", "Цена реализации, руб.", "Предельная цена, руб.", "Новая себестоимость"},
		{"test", "101", "752.3500000000001", "800", "200"},
	}
	got, err := markets.ReadUnitSheet(rows, "test", "101")
	if err != nil || got.Cost != "" || got.SitePrice != "752.35" {
		t.Fatalf("price: %+v %v", got, err)
	}
	rows[0] = append(rows[0], "Цена для покупателя в России")
	rows[1] = append(rows[1], "700")
	if _, err := markets.ReadUnitSheet(rows, "test", "101"); err == nil {
		t.Fatal("ambiguous buyer prices")
	}
}
