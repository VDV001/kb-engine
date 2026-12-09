package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMarketsImportCostsQuotedCSV(t *testing.T) {
	settings, _, _ := newServerSettings(t)
	cabinet, err := settings.AddOzon("Synthetic CSV", "42", "k-1", false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "costs.csv")
	body := "Артикул,Себестоимость,Комментарий\nfixture-1,125.50,\"Пометка; склад\nпродолжение\"\nfixture-2,200,Обычно\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := settings.ImportCosts(cabinet.ID, path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Read != 2 || got.Costs["fixture-1"] != 125.50 || got.Costs["fixture-2"] != 200 {
		t.Fatalf("imported costs = %+v; expected both synthetic rows", got.Costs)
	}
	if got.Report == nil || len(got.Report.Rows) != 2 || got.Report.Rows[1].Line != 4 {
		t.Fatalf("report = %+v; second record starts on physical line 4", got.Report)
	}
}
