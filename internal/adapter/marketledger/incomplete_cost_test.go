package marketledger

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

func TestReportRetainsImportedSaleWithMissingPurchase(t *testing.T) {
	desk := NewDesk(filepath.Join(t.TempDir(), "ledger.json"))
	sale := domain.MarketMovementInput{Kind: "sale", Date: "2026-12-03", Product: "A", Channel: "Ozon", Units: 3, UnitPrice: 100000}
	if err := desk.ledger.ImportWithBindings([]usecase.Record{{Input: sale, ExternalKey: "ozon:sale-1"}}, nil); err != nil {
		t.Fatal(err)
	}
	addReceipt := func(units, price int64) {
		t.Helper()
		if err := desk.ledger.Add(domain.MarketMovementInput{Kind: "receipt", Date: "2026-12-02", Product: "A", Units: units, UnitPrice: price}); err != nil {
			t.Fatal(err)
		}
	}
	addReceipt(2, 40000)
	query := Query{From: "2026-12-03", To: "2026-12-03", Channel: "Ozon", Product: "A"}
	view, err := desk.report(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	total := view.Groups[0]
	if total.Revenue != 300000 || total.Cost != 80000 || total.UnknownCostUnits != 1 || len(view.Sales) != 1 {
		t.Fatalf("imported sale must remain in the report: %+v", view)
	}
	if portable := portableReport(view.MarketLedger); !reflect.DeepEqual(view.Groups, portable) {
		t.Fatalf("portable and native projections differ: %+v and %+v", portable, view.Groups)
	}
	sections := exportSections(query, view)
	summary := slices.IndexFunc(sections, func(s exportSection) bool { return s.name == "Показатели" })
	profit := slices.IndexFunc(sections[summary].rows, func(row []any) bool { return row[0] == "Прибыль до налогов, ₽" })
	if profit < 0 || sections[summary].rows[profit][1] != "Расчет неполный" {
		t.Fatalf("export shows a final profit for incomplete FIFO: %+v", sections[summary].rows)
	}
	addReceipt(3, 65000)
	corrected, err := desk.report(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if total := corrected.Groups[0]; total.UnknownCostUnits != 0 || total.Cost != 145000 || total.Profit != 155000 || corrected.Stock[0].Value != 130000 || corrected.Revision == view.Revision {
		t.Fatalf("backdated receipt did not recalculate report: %+v", corrected)
	}
}

func TestReportSourceGapsRespectSelectedPeriodAndAccount(t *testing.T) {
	statuses := []usecase.SourceStatus{
		{Platform: "Ozon", Account: "primary", From: "2026-12-01", To: "2026-12-05", Complete: true},
		{Platform: "Ozon", Account: "secondary", From: "2026-12-03", To: "2026-12-05"},
		{Platform: "Ozon", Account: "secondary", From: "2026-12-01", To: "2026-12-10"},
		{Platform: "Wildberries", Account: "primary", From: "2026-11-01", To: "2026-11-30"},
	}
	query := Query{From: "2026-12-03", To: "2026-12-03"}
	if got := reportSourceGaps(statuses, query); !slices.Equal(got, []string{"Ozon/secondary"}) {
		t.Fatalf("unexpected gaps: %v", got)
	}
	query.Account = "Ozon/primary"
	if got := reportSourceGaps(statuses, query); len(got) > 0 {
		t.Fatalf("unrelated source blocks the selected account: %v", got)
	}
}

func TestExportHidesProfitForGroupsAffectedBySourceGap(t *testing.T) {
	sections := exportTotals(reportData{
		SourceGaps: []string{"Ozon/secondary"},
		Groups: []reportGroup{
			{Kind: "total", Revenue: 10000, Profit: 1000},
			{Kind: "product", Name: "A", Revenue: 10000, Profit: 1000},
			{Kind: "channel", Name: "Ozon", Revenue: 5000, Profit: 200},
			{Kind: "channel", Name: "Wildberries", Revenue: 5000, Profit: 800},
		},
	})
	if got := sections[1].rows[0][3]; got != "Расчет неполный" {
		t.Errorf("product profit is shown as complete: %v", got)
	}
	if got := sections[2].rows[0][3]; got != "Расчет неполный" {
		t.Errorf("Ozon profit is shown as complete: %v", got)
	}
	if got := sections[2].rows[1][3]; got != float64(8) {
		t.Errorf("complete Wildberries profit was changed: %v", got)
	}
}
