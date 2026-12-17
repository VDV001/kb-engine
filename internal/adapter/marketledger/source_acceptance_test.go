package marketledger

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type empty932Feed struct{ err error }

func (f empty932Feed) Page(context.Context, usecase.SourceStatus, string) (usecase.SourcePage, error) {
	return usecase.SourcePage{}, f.err
}

func TestDVK932EmptyAndUnavailableAreDifferent(t *testing.T) {
	desk := NewDesk(filepath.Join(t.TempDir(), "fake.json"))
	if err := desk.ledger.ImportWithBindings(fakeRecords(), fakeBindings()); err != nil {
		t.Fatal(err)
	}
	oz := usecase.SourceStatus{Platform: "Ozon", Account: "demo-ozon", From: "2026-12-10", To: "2026-12-10", AsOf: "2026-12-11"}
	wb := usecase.SourceStatus{Platform: "Wildberries", Account: "demo-wb", From: "2026-12-10", To: "2026-12-10", AsOf: "2026-12-11"}
	if err := desk.ledger.Sync(t.Context(), empty932Feed{}, oz); err != nil {
		t.Fatal(err)
	}
	if err := desk.ledger.Sync(t.Context(), empty932Feed{usecase.ErrFeedUnavailable}, wb); err != nil {
		t.Fatal(err)
	}
	view, err := desk.report(t.Context(), Query{From: oz.From, To: oz.To})
	if err != nil {
		t.Fatal(err)
	}
	good, bad := false, false
	for _, s := range view.Sources.Status {
		if s.Account == oz.Account {
			good = s.Complete && s.Received == 0 && s.LastConfirmedAsOf != ""
		}
		if s.Account == wb.Account {
			bad = !s.Complete && s.Received == 0 && s.LastConfirmedAsOf == ""
		}
	}
	if !good || !bad || len(view.SourceGaps) != 1 || view.SourceGaps[0] != "Wildberries/demo-wb" {
		t.Fatalf("incorrect reporting: %+v", view.Sources)
	}
}

func TestDVK932SourceErrorsDoNotExposeCredentialCanary(t *testing.T) {
	const canary = "SYNTHETIC_932_CREDENTIAL_CANARY"
	upstream := fmt.Errorf("%w: %s", usecase.ErrSourceBatch, canary)
	desk := NewDesk(filepath.Join(t.TempDir(), "fake.json"))
	if err := desk.ledger.ImportWithBindings(fakeRecords(), fakeBindings()); err != nil {
		t.Fatal(err)
	}
	status := usecase.SourceStatus{Platform: "Ozon", Account: "demo-ozon", AsOf: "2026-12-11"}
	err := desk.ledger.Sync(t.Context(), empty932Feed{upstream}, status)
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Fatal("provider error was swallowed or propagated with credentials")
	}
	for _, candidate := range []error{upstream, err} {
		w := httptest.NewRecorder()
		respond(w, candidate)
		if w.Code != 422 || strings.Contains(w.Body.String(), canary) {
			t.Fatal("synthetic credential exposed or source error status changed")
		}
	}
}
