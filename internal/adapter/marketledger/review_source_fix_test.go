package marketledger

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type reviewSourceFeed map[string]usecase.SourcePage

func (f reviewSourceFeed) Page(_ context.Context, _ usecase.SourceStatus, cursor string) (usecase.SourcePage, error) {
	return f[cursor], nil
}

func TestReviewSourcePagesMergeAdvertisingLink(t *testing.T) {
	seed := fakeRecords()
	receipt, accrual, report := seed[0], seed[3], seed[4]
	receipt.Input.Units = 20
	report.Source = new(*accrual.Source)
	report.Input.Advertising = 12000
	linked := report
	linked.AdvertisingAccrualKey = accrual.ExternalKey
	conflict := linked
	conflict.AdvertisingAccrualKey = "demo:other-accrual"
	otherCabinet := linked
	otherCabinet.Source = new(*linked.Source)
	otherCabinet.Source.Account = "another-cabinet"
	otherSKU := linked
	otherSKU.Source = new(*linked.Source)
	otherSKU.Source.SKU = "another-sku"
	otherSettlement := linked
	otherSettlement.PaidOn = "2026-12-11"
	invalidCharge := linked
	invalidCharge.SuppressedAdvertising = 1
	status := usecase.SourceStatus{
		Platform: accrual.Source.Platform, Account: accrual.Source.Account, AsOf: "2026-12-09",
		From: "2026-12-01", To: "2026-12-31", Expected: 2, ExpectedExpenses: 103000,
	}

	for _, tc := range []struct {
		name          string
		first, second usecase.Record
		invalid       bool
	}{
		{name: "key on second page", first: report, second: linked},
		{name: "key on first page", first: linked, second: report},
		{name: "same key on both pages", first: linked, second: linked},
		{name: "conflicting keys", first: linked, second: conflict, invalid: true},
		{name: "cabinet outside scope", first: report, second: otherCabinet, invalid: true},
		{name: "different SKU", first: report, second: otherSKU, invalid: true},
		{name: "different settlement date", first: report, second: otherSettlement, invalid: true},
		{name: "invalid duplicate advertising", first: report, second: invalidCharge, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desk := NewDesk(filepath.Join(t.TempDir(), "journal.json"))
			if err := desk.ledger.ImportWithBindings([]usecase.Record{receipt}, fakeBindings()); err != nil {
				t.Fatal(err)
			}
			feed := reviewSourceFeed{
				"":       {Rows: []usecase.Record{tc.first}, Next: "second"},
				"second": {Rows: []usecase.Record{tc.second, accrual}},
			}
			err := desk.ledger.Sync(t.Context(), feed, status)
			if tc.invalid {
				if !errors.Is(err, usecase.ErrSourceBatch) {
					t.Fatalf("Sync error = %v, want ErrSourceBatch", err)
				}
				feed["second"] = usecase.SourcePage{Rows: []usecase.Record{linked, accrual}}
				err = desk.ledger.Sync(t.Context(), feed, status)
			}
			if err != nil {
				t.Fatal(err)
			}
			view, err := desk.report(t.Context(), Query{})
			if err != nil {
				t.Fatal(err)
			}
			if len(view.Groups) == 0 || view.Groups[0].Advertising != accrual.Input.Advertising {
				t.Fatalf("want only the booked advertising charge of %d, got %+v", accrual.Input.Advertising, view.Groups)
			}
		})
	}
}

func TestReviewSourceGapPersistsUntilSameWindowCompletes(t *testing.T) {
	desk := NewDesk(filepath.Join(t.TempDir(), "journal.json"))
	if err := desk.ledger.ImportWithBindings(fakeRecords(), fakeBindings()); err != nil {
		t.Fatal(err)
	}
	dec := usecase.SourceBatch{
		Platform: "Ozon", Account: "demo-ozon", From: "2026-12-01", To: "2026-12-31",
		AsOf: "2027-01-02", Expected: 2, Incomplete: true,
	}
	jan := usecase.SourceBatch{
		Platform: dec.Platform, Account: dec.Account, From: "2027-01-01", To: "2027-01-31",
		AsOf: "2027-02-02",
	}
	apply := func(batches ...usecase.SourceBatch) {
		t.Helper()
		if err := desk.ledger.ApplySources(batches); err != nil {
			t.Fatal(err)
		}
	}
	checkGaps := func(window usecase.SourceBatch, want int) {
		t.Helper()
		query := Query{From: window.From, To: window.To, Channel: window.Platform, Account: window.Platform + "/" + window.Account}
		view, err := desk.report(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		if len(view.SourceGaps) != want {
			t.Fatalf("%s..%s: source gaps = %v, want %d", window.From, window.To, view.SourceGaps, want)
		}
	}
	apply(dec)
	checkGaps(dec, 1)
	apply(jan)
	checkGaps(dec, 1)
	checkGaps(jan, 0)

	dec.Incomplete = false
	dec.AsOf = "2027-02-03"
	dec.Rows = fakeBatches("initial")[0].Rows
	dec.ExpectedExpenses = 99000
	apply(dec)
	checkGaps(dec, 0)
	checkGaps(jan, 0)
	sources, err := desk.ledger.Sources()
	if err != nil {
		t.Fatal(err)
	}
	if len(sources.Status) != 2 || sources.Status[0].LastConfirmedAsOf != dec.AsOf || sources.Status[1].LastConfirmedAsOf != jan.AsOf {
		t.Fatalf("want confirmation per window, got %+v", sources.Status)
	}
}
