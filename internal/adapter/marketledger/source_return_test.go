package marketledger

import (
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

func TestLateImportedReturnRecalculatesPastReportAndKeepsHistory(t *testing.T) {
	desk := NewDesk(filepath.Join(t.TempDir(), "synthetic.json"))
	records := fakeRecords()
	if err := desk.ledger.ImportWithBindings(records, fakeBindings()); err != nil {
		t.Fatal(err)
	}
	if err := desk.ledger.ApplySources(fakeBatches("initial")); err != nil {
		t.Fatal(err)
	}
	q := Query{From: "2026-12-05", To: "2026-12-07"}
	before, err := desk.report(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	row := usecase.Record{ExternalKey: "synthetic:late-return", Version: 1, Source: records[3].Source, AccruedOn: "2026-12-14",
		Input: domain.MarketMovementInput{Kind: "return", Date: "2026-12-07", Product: "A", Channel: "Ozon", Units: 1, OriginalSaleID: 4, RestockDisposition: "sellable"}}
	batch := usecase.SourceBatch{Platform: "Ozon", Account: "demo-ozon", From: q.From, To: q.To, AsOf: "2026-12-14", Expected: 1, Rows: []usecase.Record{row}}
	for range 2 {
		if err := desk.ledger.ApplySources([]usecase.SourceBatch{batch}); err != nil {
			t.Fatal(err)
		}
	}
	after, err := desk.report(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Returns) != 1 || after.Groups[0].Profit != before.Groups[0].Profit-70000 {
		t.Fatalf("unexpected report change: %+v", after)
	}
	t.Logf("profit: %d → %d, original FIFO: %d, source changes: %d", before.Groups[0].Profit, after.Groups[0].Profit, after.Returns[0].OriginalCost, len(after.Sources.Changes))
	if len(after.Sources.Changes) != 1 {
		t.Fatalf("late imported return history: %+v", after.Sources.Changes)
	}
	if change := after.Sources.Changes[0]; change.Key != row.ExternalKey || change.OriginalSaleID != 4 || change.Date != row.Input.Date || change.AsOf != batch.AsOf {
		t.Fatalf("late return cannot be traced to its sale: %+v", change)
	}
}
