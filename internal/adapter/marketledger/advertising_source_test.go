package marketledger

import (
	"context"
	"path/filepath"
	"testing"

	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type advertisingTestFeed []usecase.Record

func (f advertisingTestFeed) Page(_ context.Context, _ usecase.SourceStatus, _ string) (usecase.SourcePage, error) {
	return usecase.SourcePage{Rows: f}, nil
}

func TestAdvertisingSourceAccrual(t *testing.T) {
	for _, accrualFirst := range []bool{false, true} {
		name := "report first"
		if accrualFirst {
			name = "accrual first"
		}
		t.Run(name, func(t *testing.T) {
			desk := NewDesk(filepath.Join(t.TempDir(), "journal.json"))
			ledger := desk.ledgerFor("")
			seed := fakeRecords()
			receipt, accrual, report := seed[0], seed[3], seed[4]
			receipt.Input.Units = 20
			accrual.Input.Advertising = 15000
			report.Source = accrual.Source
			report.AdvertisingAccrualKey = accrual.ExternalKey
			report.Input.Advertising = 12000

			// A different charge can match the accrual's amount, date, SKU and cabinet.
			independent := accrual
			independent.ExternalKey = "demo:ads:independent"
			otherCabinet := report
			otherCabinet.ExternalKey = "demo:ads:another-cabinet"
			otherCabinet.Source = new(*report.Source)
			otherCabinet.Source.Account = "second-cabinet"
			bindings := append(fakeBindings(), usecase.Binding{ExternalSKU: *otherCabinet.Source, Product: "A"})
			initial := []usecase.Record{receipt}
			if !accrualFirst {
				legacyReport := report
				legacyReport.AdvertisingAccrualKey = ""
				initial = append(initial, legacyReport)
			}
			if err := ledger.ImportWithBindings(initial, bindings); err != nil {
				t.Fatal(err)
			}

			batch := func(row usecase.Record, expected int64) usecase.SourceBatch {
				return usecase.SourceBatch{
					Platform: row.Source.Platform, Account: row.Source.Account, AsOf: "2026-12-09",
					Expected: 1, ExpectedExpenses: expected, Rows: []usecase.Record{row},
				}
			}
			apply := func(b usecase.SourceBatch) {
				t.Helper()
				if err := ledger.ApplySources([]usecase.SourceBatch{b}); err != nil {
					t.Fatal(err)
				}
			}
			sync := func(b usecase.SourceBatch) {
				t.Helper()
				if err := ledger.Sync(t.Context(), advertisingTestFeed(b.Rows), b.SourceStatus); err != nil {
					t.Fatal(err)
				}
			}
			verify := func(want map[string]int64) {
				t.Helper()
				view, err := desk.report(t.Context(), Query{})
				if err != nil {
					t.Fatal(err)
				}
				if len(view.Sales) != len(want) {
					t.Fatalf("sales = %d, want %d", len(view.Sales), len(want))
				}
				var total int64
				for _, sale := range view.Sales {
					key := view.SaleOrigins[sale.ID].ExternalKey
					expected, ok := want[key]
					if !ok || sale.Advertising != expected {
						t.Errorf("sale %s: advertising = %d, want %d", key, sale.Advertising, expected)
					}
					if key == report.ExternalKey && (sale.Commission != 24000 || sale.Logistics != 12000 || sale.Units != 2) {
						t.Errorf("advertising reconciliation affected other sale fields: %+v", sale.MarketMovementInput)
					}
					total += expected
				}
				for _, group := range view.Groups {
					if group.Kind == "total" && group.Advertising == total {
						return
					}
				}
				t.Errorf("want total advertising %d, got groups %+v", total, view.Groups)
			}

			accrualBatch := batch(accrual, 55000)
			reportBatch := batch(report, 48000)
			if accrualFirst {
				sync(accrualBatch)
				apply(reportBatch)
			} else {
				apply(reportBatch)
				verify(map[string]int64{report.ExternalKey: 12000})
				incomplete := accrualBatch
				incomplete.Incomplete = true
				apply(incomplete)
				verify(map[string]int64{report.ExternalKey: 12000})
				sync(accrualBatch)
			}
			apply(batch(independent, 55000))
			apply(batch(otherCabinet, 48000))

			// Repeat the paged import after persisting the result.
			sync(reportBatch)
			want := map[string]int64{
				accrual.ExternalKey: 15000, report.ExternalKey: 0,
				independent.ExternalKey: 15000, otherCabinet.ExternalKey: 12000,
			}
			verify(want)

			report.Version = 2
			report.Input.Advertising = 13000
			apply(batch(report, 49000))
			verify(want)
			sources, err := ledger.Sources()
			if err != nil {
				t.Fatal(err)
			}
			if len(sources.Changes) != 1 || sources.Changes[0].PreviousExpenses != 48000 || sources.Changes[0].Expenses != 49000 {
				t.Fatalf("source history must retain raw totals: %+v", sources.Changes)
			}
			accrual.Version = 2
			accrual.Input.Advertising = 0
			sync(batch(accrual, 40000))
			want[accrual.ExternalKey] = 0
			verify(want)
		})
	}
}
