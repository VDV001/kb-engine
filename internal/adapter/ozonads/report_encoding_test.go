package ozonads

import (
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestReportReadsPublishedCSVFormat(t *testing.T) {
	t.Parallel()
	const csv = "Кампания по продвижению товаров\r\n" +
		"\"sku;Название товара;Показы;Клики;Расход, ?, с НДС;Заказы;Продажи, ?;Продажи с заказов модели, ?\"\r\n" +
		"\"101;Пример;120;38;245,50;2;1600,00;0,00\"\r\n" +
		"\"Всего;;120;38;245,50;2;1600,00;0,00\"\r\n"
	raw, err := charmap.Windows1251.NewEncoder().Bytes([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := parseCSV(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want one product", len(rows))
	}
	row := rows[0]
	if row.SKU != "101" || row.Impressions != 120 || row.Clicks != 38 || row.Orders != 2 ||
		row.Spend.String() != "245.50" || row.Sales.String() != "1600.00" {
		t.Fatalf("unexpected product %+v", row)
	}
}

func TestReportReadsEmptyPublishedCSV(t *testing.T) {
	t.Parallel()
	const csv = "SKU;Название;Показы;Клики;Расход;Заказы;Выручка\nBcero;;0;0;0;0;0\n"
	rows, err := parseCSV([]byte(csv))
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty Ozon report: rows = %v, err = %v", rows, err)
	}
}
