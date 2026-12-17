package marketledger

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

func BenchmarkReport500Operations(b *testing.B) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		b.Skip("sqlite3 is required")
	}
	repo := fileRepository(filepath.Join(b.TempDir(), "performance.json"))
	state := usecase.State{}
	for i := range 250 {
		id := fmt.Sprintf("sku-%d", i)
		state.Records = append(state.Records,
			usecase.Record{Input: domain.MarketMovementInput{Kind: "receipt", Date: "2026-12-01", Product: id, Units: 2, UnitPrice: 80000}},
			usecase.Record{Input: domain.MarketMovementInput{Kind: "sale", Date: "2026-12-02", Product: id, Channel: "Ozon", Units: 1, UnitPrice: 140000, Commission: 10000}})
	}
	if err := repo.write(state); err != nil {
		b.Fatal(err)
	}
	view := NewDesk(string(repo))
	q := Query{From: "2026-12-01", To: "2026-12-07"}
	for b.Loop() {
		report, err := view.report(b.Context(), q)
		if err != nil {
			b.Fatal(err)
		}
		if report.Groups[0].Profit != 12_500_000 {
			b.Fatalf("unexpected profit %d", report.Groups[0].Profit)
		}
	}
}
