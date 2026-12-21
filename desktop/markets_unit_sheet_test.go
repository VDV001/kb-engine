package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/tablefile"
	"github.com/xuri/excelize/v2"
)

func TestOzonPriceTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prices.xlsx")
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	if _, err := f.NewSheet("Товары и цены"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellValue("Sheet1", "A1", "Инструкция"); err != nil {
		t.Fatal(err)
	}
	for cell, v := range map[string]any{
		"A1": "Основные характеристики товара", "A2": "Артикул", "B2": "SKU",
		"R2": "Цена реализации, руб.", "X2": "Себестоимость", "BE2": "Новая себестоимость",
		"A3": "Нередактируемое", "X4": "Подсказка", "A5": "test-01", "B5": 12345,
		"R5": 752.3500000000001, "X5": 220, "BE5": 300,
	} {
		if err := f.SetCellValue("Товары и цены", cell, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	rows, err := tablefile.Read(path)
	if err != nil || len(rows) != 1 || len(rows[0]) == 0 || rows[0][0] != "Инструкция" {
		t.Fatalf("default reader changed: %v", err)
	}
	got, err := readUnitPriceFile(path, "test-01", "12345")
	if err != nil || !got.RealizationPrice || got.Cost != "220.00" || got.SitePrice != "752.35" {
		t.Fatalf("template: %+v %v", got, err)
	}
	if _, err := readUnitPriceFile(path, "test-01", "999"); err == nil {
		t.Fatal("accepted wrong SKU")
	}
}

func TestUnitPriceLegacyFormats(t *testing.T) {
	dir := t.TempDir()
	sheet := filepath.Join(dir, "prices.xlsx")
	csv := filepath.Join(dir, "prices.csv")
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	for cell, value := range map[string]string{"A1": "Артикул продавца", "B1": "Цена для покупателя в России", "A2": "001", "B2": "701,25"} {
		if err := f.SetCellValue("Sheet1", cell, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.SaveAs(sheet); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(csv, []byte("Артикул продавца;Цена для покупателя в России\n001;701,25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{sheet, csv} {
		got, err := readUnitPriceFile(path, "001", "123")
		if err != nil || got.SitePrice != "701.25" || got.RealizationPrice || got.Cost != "" {
			t.Errorf("%s: %+v %v", path, got, err)
		}
	}
}
