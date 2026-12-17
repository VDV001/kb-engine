package marketledger

import (
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestPortableTotalsMatchSQL(t *testing.T) {
	desk := NewDesk(filepath.Join(t.TempDir(), "proof.json"))
	if err := desk.ledger.ImportWithBindings(fakeRecords(), fakeBindings()); err != nil {
		t.Fatal(err)
	}
	moves := []domain.MarketMovementInput{
		{Kind: "return", Date: "2026-12-08", Product: "B", Channel: "Ozon", Units: 1, OriginalSaleID: 5, RestockDisposition: "sellable"},
		{Kind: "charge", Date: "2026-12-09", Channel: "Ozon", OtherExpense: 11000, Description: "Хранение"},
	}
	for _, move := range moves {
		if err := desk.ledger.Add(move); err != nil {
			t.Fatal(err)
		}
	}
	report, err := desk.ledger.Report("", "")
	if err != nil {
		t.Fatal(err)
	}
	groups := portableReport(report.Ledger)
	if groups[0].Revenue != 570000 || groups[0].Profit != 90000 || groups[0].Unallocated != 11000 {
		t.Fatalf("invalid portable totals: %+v", groups[0])
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return
	}
	fromSQL, err := sqlReport(t.Context(), report.Ledger, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(groups, fromSQL) {
		t.Fatalf("totals differ: portable %+v SQL %+v", groups, fromSQL)
	}
}
