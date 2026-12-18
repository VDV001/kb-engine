package marketledger

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/ozon"
	"github.com/daniil/kb-engine/internal/domain"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

type ozonJournalTestResponse struct{ body string }

func (r *ozonJournalTestResponse) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

func TestOzonJournalPreservesVerifiedDayWhenSourceResponseIsInvalid(t *testing.T) {
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "manual.json")
	desk := NewDesk(path)
	response := &ozonJournalTestResponse{body: `{"accruals":[{"accrual_id":1,"date":"2026-12-16","total_amount":{"amount":"12.34","currency":"RUB"}}]}`}
	client := ozon.Client{BaseURL: "https://ozon.invalid", HTTP: &http.Client{Transport: response}}
	refresh := func(at time.Time) error {
		docs, err := client.AccrualDocuments(t.Context(), day, day)
		if err != nil {
			return err
		}
		_, err = desk.ReplaceOzonJournal("cabinet", day, at, docs)
		return err
	}
	if err := refresh(day); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		`{}`, `null`, `{"accruals":null}`,
		`{"accruals":[{"accrual_id":2,"date":"2026-12-15","total_amount":{"amount":"20.00","currency":"RUB"}}]}`,
	} {
		response.body = invalid
		if err := refresh(day.Add(time.Hour)); err == nil {
			t.Errorf("accepted invalid statement %s", invalid)
		}
		saved, err := NewDesk(path).OzonJournal("cabinet", day)
		if err != nil || !saved.Confirmed || saved.Total != 1234 || saved.CheckedAt != day.Format(time.RFC3339) {
			t.Fatalf("verified statement changed: %+v, %v", saved, err)
		}
	}
	response.body = `{"accruals":[]}`
	if err := refresh(day.Add(2 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	saved, err := NewDesk(path).OzonJournal("cabinet", day)
	if err != nil || !saved.Confirmed || saved.Total != 0 || len(saved.Operations) != 0 {
		t.Fatalf("explicit empty statement not confirmed: %+v, %v", saved, err)
	}
}

func TestOzonJournalChecksProviderTotalsAndKeepsRevisions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual.json")
	ledger := NewDesk(path).ledger
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	doc := markets.OzonAccrualDocument{
		ID: "9007199254740999", Day: day, Unit: "posting-1", Total: domain.NewMoney(100009),
		Lines: []markets.OzonAccrual{
			{Day: day, SKU: "123", Kind: markets.AccrualSale, Qty: 1, Amount: domain.NewMoney(125050)},
			{Day: day, SKU: "123", Kind: markets.AccrualCommission, Amount: domain.NewMoney(-19008)},
			{Day: day, SKU: "123", Kind: markets.AccrualService, TypeID: 32, Amount: domain.NewMoney(-6033)},
		},
	}
	save := func(account string, docs ...markets.OzonAccrualDocument) usecase.OzonJournalDay {
		t.Helper()
		snapshot, err := ledger.ReplaceOzonJournal(account, day, day.Add(time.Hour), docs)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	initial := save("cabinet-a", doc)
	if initial.ControlTotal != 100009 || initial.Total != initial.ControlTotal || initial.Operations[0].ID != doc.ID ||
		!slices.ContainsFunc(initial.Operations[0].Lines, func(line usecase.OzonJournalLine) bool {
			return line.Kind == markets.AccrualCommission && line.Amount == -19008
		}) {
		t.Fatalf("initial: %+v", initial)
	}
	if repeat := save("cabinet-a", doc); len(repeat.Changes) != 0 || repeat.Operations[0].Revision != 1 {
		t.Fatalf("unchanged report made a revision: %+v", repeat)
	}
	bad := doc
	bad.Total = domain.NewMoney(100010)
	if _, err := ledger.ReplaceOzonJournal("cabinet-a", day, day.Add(time.Hour), []markets.OzonAccrualDocument{bad}); !errors.Is(err, usecase.ErrOzonJournalMismatch) {
		t.Fatalf("accepted a one-kopeck mismatch: %v", err)
	}
	if _, err := ledger.ReplaceOzonJournal("cabinet-a", day, day.Add(time.Hour), []markets.OzonAccrualDocument{doc, doc}); !errors.Is(err, usecase.ErrOzonJournalMismatch) {
		t.Fatalf("accepted duplicate accrual ID: %v", err)
	}
	ledger = NewDesk(path).ledger
	if saved, err := ledger.OzonJournal("cabinet-a", day); err != nil || saved.Total != initial.Total || len(saved.Operations) != 1 {
		t.Fatalf("last verified report not preserved: %+v, %v", saved, err)
	}
	updated := doc
	updated.Total = domain.NewMoney(100000)
	updated.Lines = append(append([]markets.OzonAccrual(nil), doc.Lines...), markets.OzonAccrual{Day: day, Kind: markets.AccrualRest, Amount: domain.NewMoney(-9)})
	if next := save("cabinet-a", updated); next.Total != 100000 || next.Operations[0].Revision != 2 || len(next.Changes) != 1 || next.Changes[0].Previous != 100009 {
		t.Fatalf("correction: %+v", next)
	}
	if stale, err := ledger.ReplaceOzonJournal("cabinet-a", day, day, []markets.OzonAccrualDocument{doc}); err != nil || stale.Total != 100000 {
		t.Fatalf("older request replaced newer data: %+v, %v", stale, err)
	}
	if empty := save("cabinet-b"); len(empty.Operations) != 0 || empty.Total != 0 || !empty.Confirmed {
		t.Fatalf("confirmed empty cabinet: %+v", empty)
	}
	if a, err := ledger.OzonJournal("cabinet-a", day); err != nil || a.Total != 100000 {
		t.Fatalf("cabinet isolation: %+v, %v", a, err)
	}
}
