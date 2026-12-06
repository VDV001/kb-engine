package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
)

func TestOzonAdsSnapshotDoesNotUseConflictingAttributedSales(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-fixture"
	report := adsReportView{Rows: []adsProduct{
		{SKU: "101", Spend: "40.00", Sales: "0.00", ActualDRR: new(62.5)},
		{SKU: "102", Spend: "40.00", Sales: "64.00", ActualDRR: new(62.5)},
		{SKU: "103", Spend: "40.00", Sales: "0.00"},
	}}
	// Read an existing snapshot, then verify normalization also survives
	// saving and reading the corrected representation.
	for range 2 {
		if err := settings.saveAdsReport(id, report); err != nil {
			t.Fatal(err)
		}
		got, err := settings.lastAdsReport(id)
		if err != nil || got == nil {
			t.Fatalf("read saved report: %v", err)
		}
		if row := got.Rows[0]; !row.SalesConflict || row.Sales != "" || row.ActualDRR == nil || *row.ActualDRR != 62.5 {
			t.Errorf("conflicting sales: %+v", row)
		}
		if row := got.Rows[1]; row.SalesConflict || row.Sales != "64.00" {
			t.Errorf("valid sales: %+v", row)
		}
		if row := got.Rows[2]; row.SalesConflict || row.Sales != "0.00" {
			t.Errorf("actual zero: %+v", row)
		}
		report = *got
	}
}

func TestOzonAdsSnapshotReplacesSamePeriod(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	id := "ozads-fixture"
	first := adsReportView{Campaign: "42", From: "2026-11-01", To: "2026-11-03", Rows: []adsProduct{{SKU: "101", Clicks: 8, Orders: new(uint64(2)), Spend: "3.50"}}}
	if err := settings.saveAdsReport(id, first); err != nil {
		t.Fatal(err)
	}
	first.Rows[0].Clicks = 10
	first.Rows[0].Spend = "4.25"
	if err := settings.saveAdsReport(id, first); err != nil {
		t.Fatal(err)
	}
	got, err := settings.lastAdsReport(id)
	if err != nil || got == nil || len(got.Rows) != 1 || got.Rows[0].Clicks != 10 || got.Rows[0].Spend != "4.25" {
		t.Fatalf("report = %+v, err = %v", got, err)
	}
	isolated, err := settings.lastAdsReport("ozads-other")
	if err != nil || isolated != nil {
		t.Fatalf("different cabinet read report %+v, err = %v", isolated, err)
	}
	fi, err := os.Stat(settings.adsReportPath(id))
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("report permissions = %o, want 0600", got)
	}
}

func TestOzonAdsUsesExistingAppearanceAndConnectionSettings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		path string
		want string
	}{
		{"frontend/app.js", `["mk-ads", "Маркеты: реклама"`},
		{"frontend/style.css", `body:not(.no-mk-ads) .mk-ads-summary`},
		{"frontend/index.html", `data-mk-tab="ads"`},
		{"frontend/index.html", `id="conn-ozon-ads"`},
	} {
		body, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), tc.want) {
			t.Errorf("%s: missing %s", tc.path, tc.want)
		}
	}
}

func TestOzonAdsRemovalIgnoresBrokenSellerCosts(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-test"
	addAdsTestConnection(t, settings, id)
	if err := settings.saveAdsReport(id, adsReportView{Campaign: "42"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.costsPath(), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := newGoogleDesk(settings).Remove(id); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.tokens.Get(connKeyAccount(id)); !errors.Is(err, keychain.ErrNotFound) {
		t.Errorf("advertising secret still present or unreadable: %v", err)
	}
	if _, err := os.Stat(settings.adsReportPath(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("advertising report still present or unreadable: %v", err)
	}
}

func TestOzonAdsRejectsConcurrentReportsForSameAccount(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	addAdsTestConnection(t, settings, "ozads-first")
	addAdsTestConnection(t, settings, "ozads-second")
	started, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	loaded := make(chan error, 1)
	go func() {
		_, err := settings.loadAdsReport(ctx, ep, "ozads-first", "42", "2026-11-01", "2026-11-03", time.Now)
		loaded <- err
	}()
	select {
	case <-started:
	case err := <-loaded:
		t.Fatalf("first report never reached Ozon: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() {
		close(release)
		if err := <-loaded; err == nil {
			t.Error("first report unexpectedly succeeded")
		}
		if _, err := settings.loadAdsReport(ctx, ep, "ozads-second", "42", "2026-11-01", "2026-11-03", time.Now); err == nil || requests.Load() != 2 {
			t.Errorf("retry must reach Ozon after failure: requests = %d, err = %v", requests.Load(), err)
		}
	}()
	if _, err := settings.loadAdsReport(ctx, ep, "ozads-second", "42", "2026-11-01", "2026-11-03", time.Now); err == nil || requests.Load() != 1 {
		t.Fatalf("second report must be blocked before reaching Ozon: requests = %d, err = %v", requests.Load(), err)
	}
}

type ozonAdsTestTransport func(*http.Request) (*http.Response, error)

func (f ozonAdsTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func addAdsTestConnection(t *testing.T, settings *folderSettings, id string) {
	t.Helper()
	conn := desktopconfig.Connection{ID: id, Kind: desktopconfig.ConnOzonAds, Name: id, Account: "test-client", Enabled: true}
	if err := settings.updateConfig(func(cfg *desktopconfig.Config) {
		cfg.Connections = append(cfg.Connections, conn)
	}); err != nil {
		t.Fatal(err)
	}
	if err := settings.tokens.Set(connKeyAccount(id), "test-secret"); err != nil {
		t.Fatal(err)
	}
}

func TestOzonAdsLoadsReportDespiteFailedCompetitiveBids(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-scenarios"
	addAdsTestConnection(t, settings, id)
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		code := http.StatusOK
		switch req.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign":
			body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"}]}`
		case "/api/client/statistics":
			body = `{"UUID":"fixture"}`
		case "/api/client/statistics/fixture":
			body = `{"state":"OK"}`
		case "/api/client/statistics/report":
			body = "SKU;Показы;Клики;Расход;Продажи, шт.;Продажи, ₽;В корзину\n101;100;10;30;2;400;5\n102;0;0;0;;0;0\n"
		case "/api/client/campaign/42/v2/products":
			body = `{"products":[{"sku":"101","bid":"5000000"}]}`
		case "/api/client/campaign/42/products/bids/competitive":
			code = http.StatusForbidden
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if _, err := settings.loadAdsReport(t.Context(), ep, id, "42", "2026-11-01", "2026-11-03", func() time.Time { return at }); err != nil {
		t.Fatal(err)
	}
	got, err := settings.lastAdsReport(id)
	if err != nil || got == nil || len(got.Rows) != 2 || got.BidsAt == nil || !got.BidsAt.Equal(at) || len(got.BidsWarnings) != 1 {
		t.Fatalf("saved report = %+v, err = %v", got, err)
	}
	row, unknown := got.Rows[0], got.Rows[1]
	if row.CurrentBid != "5" || row.CompetitiveBid != "" || row.Carts == nil || *row.Carts != 5 ||
		row.CTR == nil || *row.CTR != 10 || row.ActualDRR == nil || *row.ActualDRR != 7.5 || row.Orders != nil || row.SoldUnits == nil || *row.SoldUnits != 2 ||
		unknown.Orders != nil || unknown.CTR != nil || unknown.ActualDRR != nil {
		t.Fatalf("rows = %+v", got.Rows)
	}
}
