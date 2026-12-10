package ozonads

import "testing"

func TestReportDoesNotUseDirectSalesAsCombinedModelRevenue(t *testing.T) {
	t.Parallel()
	report := "SKU;Показы;Клики;Расход;Продано товаров;Продажи в продвижении, ₽;Продано товаров модели;ДРР в продвижении, %\n" +
		"101;300;120;600;8;1100;12;22,0\n" +
		"102;300;120;600;8;1100;0;22,0\n"
	rows, err := parseCSV([]byte(report))
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	if row := rows[0]; !row.SalesUnavailable || row.ModelSoldUnits == nil || *row.ModelSoldUnits != 12 ||
		row.SoldUnits == nil || *row.SoldUnits != 20 || row.Spend.Kopecks() != 60000 || row.ReportedDRR == nil || *row.ReportedDRR != 22 {
		t.Fatalf("incomplete model attribution = %+v", row)
	}
	if row := rows[1]; row.SalesUnavailable || row.Sales.Kopecks() != 110000 {
		t.Fatalf("direct-only control = %+v", row)
	}
	legacy, err := parseCSV([]byte("SKU;Показы;Клики;Расход;Заказы;Выручка, ₽;Заказы модели\n101;300;120;600;8;1100;12\n"))
	if err != nil || len(legacy) != 1 {
		t.Fatalf("legacy report with model orders = %+v, err = %v", legacy, err)
	}
	if row := legacy[0]; row.SalesUnavailable || row.Sales.Kopecks() != 110000 || row.SoldUnits != nil {
		t.Fatalf("legacy report must preserve the observed sales amount without supplying model unit counts: %+v", row)
	}
}
