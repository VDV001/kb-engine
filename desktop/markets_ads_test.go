package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	pendingPath := settings.adsPendingPath("test-client")
	if err := saveAdsPending(pendingPath, &adsPendingJob{Campaign: "42", From: "2026-11-01", To: "2026-11-01", Created: time.Now(), UUID: "old-job"}); err != nil {
		t.Fatal(err)
	}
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
	if job, err := readAdsPending(pendingPath); err != nil || job == nil || job.UUID != "old-job" {
		t.Fatal("an accepted Ozon report must survive removing the local cabinet")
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

func TestOzonAdsPendingPersistentScopeAndTerminalStates(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-pending"
	const other = "ozads-other"
	const date = "2026-11-01"
	addAdsTestConnection(t, settings, id)
	addAdsTestConnection(t, settings, other)
	if err := settings.updateConfig(func(cfg *desktopconfig.Config) {
		for i := range cfg.Connections {
			if cfg.Connections[i].ID == other {
				cfg.Connections[i].Account = "other-client"
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	var submits int
	csvCode := http.StatusOK
	csvBody := ";Кампания по продвижению товаров № 43, период 01.11.2026-01.11.2026\nsku;Показы;Клики;Расход\n101;10;1;2,00\n"
	state, statusCode := "ERROR", http.StatusOK
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		body, code := "", http.StatusOK
		switch req.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign":
			body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"},{"id":"43","advObjectType":"SKU","paymentType":"CPC"}]}`
		case "/api/client/statistics":
			submits++
			body = `{"UUID":"new-job"}`
		case "/api/client/statistics/old-job", "/api/client/statistics/new-job":
			body, code = `{"state":"`+state+`"}`, statusCode
		case "/api/client/statistics/report":
			body, code = csvBody, csvCode
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	path := settings.adsPendingPath("test-client")
	seed := func(value string) {
		t.Helper()
		if err := saveAdsPending(path, &adsPendingJob{Campaign: "42", From: date, To: date, Created: time.Now(), UUID: value}); err != nil {
			t.Fatal(err)
		}
	}
	load := func(cab, campaign, to string) error {
		_, err := settings.loadAdsReport(t.Context(), ep, cab, campaign, date, to, time.Now)
		return err
	}
	seed("old-job")
	// Other periods, campaigns and accounts must never reuse this UUID.
	for _, key := range [][3]string{{id, "42", "2026-11-02"}, {id, "43", date}, {other, "42", date}} {
		if err := load(key[0], key[1], key[2]); (key[0] == other) != (err != nil) {
			t.Fatalf("unexpected result: %v", err)
		}
	}
	if submits != 1 {
		t.Fatalf("isolated submissions: %d", submits)
	}
	// Reopen with the same local settings path, without any in-memory job state.
	settings = &folderSettings{path: settings.path, cfg: settings.snapshot().cfg, tokens: settings.tokens}
	statusCode = http.StatusServiceUnavailable
	if err := load(id, "42", date); err == nil {
		t.Fatal("temporary error expected")
	}
	if got, err := readAdsPending(path); err != nil || got == nil || got.UUID != "old-job" {
		t.Fatalf("temporary error lost pending: %v, %v", got, err)
	}
	statusCode = http.StatusNotFound
	if err := load(id, "42", date); err == nil {
		t.Fatal("404 expected")
	}
	if got, err := readAdsPending(path); err != nil || got == nil || got.UUID != "old-job" {
		t.Fatalf("404 lost pending: %v, %v", got, err)
	}
	seed("old-job")
	statusCode = http.StatusOK
	if err := load(id, "42", date); err == nil {
		t.Fatal("terminal failure expected")
	}
	if got, err := readAdsPending(path); err != nil || got != nil {
		t.Fatalf("terminal failure kept pending: %v, %v", got, err)
	}
	seed("old-job")
	state = "OK"
	if err := load(id, "42", date); err == nil || !strings.Contains(err.Error(), "другой кампании") {
		t.Fatalf("scope mismatch: %v", err)
	}
	if pending, err := readAdsPending(path); err != nil || pending != nil {
		t.Fatal("mismatched final report blocked the next request")
	}
	for _, code := range []int{http.StatusAccepted, http.StatusNoContent, http.StatusPartialContent, http.StatusOK} {
		seed("old-job")
		csvCode, csvBody = code, ""
		if code == http.StatusPartialContent {
			csvBody = "sku;Показы;Клики;Расход\n101;10;1;100\n"
		}
		if err := load(id, "42", date); err != nil {
			t.Errorf("unfinished download %d: %v", code, err)
		}
		if pending, err := readAdsPending(path); err != nil || pending == nil || pending.UUID != "old-job" {
			t.Errorf("unfinished download %d lost pending", code)
		}
	}
	csvCode = http.StatusOK
	for _, invalid := range []string{
		"sku;Показы;Клики;Расход\n101;10;1;100\nВсего;10;1;101\n",
		"sku;Показы;Клики;Расход;Расход\n101;10;1;100;200\n",
	} {
		seed("old-job")
		csvBody = invalid
		if err := load(id, "42", date); err == nil {
			t.Fatal("invalid CSV accepted")
		}
		if pending, err := readAdsPending(path); err != nil || pending != nil {
			t.Error("invalid final CSV blocked next report")
		}
	}
	seed("../corrupt")
	if err := load(id, "42", date); err == nil || !strings.Contains(err.Error(), "повреждён") {
		t.Fatalf("corrupt state: %v", err)
	}
	if submits != 1 {
		t.Fatalf("duplicate submissions: %d", submits)
	}
}

func TestOzonAdsPendingResumesAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		settings, _, _ := newSourcesSettings(t)
		const id = "ozads-resume"
		const date = "2026-11-01"
		addAdsTestConnection(t, settings, id)
		var submits int
		ready := false
		ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
			var body string
			switch req.URL.Path {
			case "/api/client/token":
				body = `{"access_token":"fixture"}`
			case "/api/client/campaign":
				body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"}]}`
			case "/api/client/statistics":
				submits++
				body = `{"UUID":"resume-job"}`
			case "/api/client/statistics/resume-job":
				body = `{"state":"IN_PROGRESS"}`
				if ready {
					body = `{"state":"OK"}`
				}
			case "/api/client/statistics/report":
				if req.URL.Query().Get("UUID") != "resume-job" {
					t.Fatal("wrong report UUID")
				}
				body = "SKU;Показы;Клики;Расход;Заказы;Выручка\n"
			default:
				t.Fatalf("unexpected request: %s", req.URL.Path)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		view, err := settings.loadAdsReport(ctx, ep, id, "42", date, date, time.Now)
		if err != nil || !view.Pending || submits != 1 {
			t.Fatalf("pending: %+v, submits=%d, err=%v", view, submits, err)
		}
		if saved, err := settings.lastAdsReport(id); saved != nil || err != nil {
			t.Fatalf("pending report was published: %+v, %v", saved, err)
		}
		settings = &folderSettings{path: settings.path, cfg: settings.snapshot().cfg, tokens: settings.tokens}
		ready = true
		view, err = settings.loadAdsReport(t.Context(), ep, id, "42", date, date, time.Now)
		if err != nil || view.Pending || submits != 1 {
			t.Fatalf("resume: %+v, submits=%d, err=%v", view, submits, err)
		}
		if saved, err := settings.lastAdsReport(id); saved == nil || err != nil {
			t.Fatalf("finished report was not saved: %+v, %v", saved, err)
		}
		if pending, err := readAdsPending(settings.adsPendingPath("test-client")); pending != nil || err != nil {
			t.Fatalf("pending not cleared: %v, %v", pending, err)
		}
	})
}

func TestOzonAdsRecoversLostResponseAfterRestart(t *testing.T) {
	for _, diskFailure := range []bool{false, true} {
		t.Run(fmt.Sprintf("diskFailure=%t", diskFailure), func(t *testing.T) {
			testOzonAdsRecoversLostResponse(t, diskFailure)
		})
	}
}

func testOzonAdsRecoversLostResponse(t *testing.T, diskFailure bool) {
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-write-failure"
	const date = "2026-11-01"
	addAdsTestConnection(t, settings, id)
	path := settings.adsPendingPath("test-client")
	var submits, downloads int
	created := time.Now().UTC()
	listed := false
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		code := http.StatusOK
		switch req.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign":
			body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"}]}`
		case "/api/client/statistics":
			submits++
			job, err := readAdsPending(path)
			if err != nil || job == nil || job.UUID != "" {
				t.Fatalf("intent missing before POST: %v, %v", job, err)
			}
			if diskFailure {
				// Move the already durable intent aside while forcing rename to fail.
				// The recovered filesystem exposes the old version again on restart.
				if err := os.Rename(path, path+".intent"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				body = `{"UUID":"accepted-job"}`
				break
			}
			return nil, errors.New("response lost")
		case "/api/client/statistics/externallist":
			body = `{"total":"0","items":[]}`
			if listed {
				body = fmt.Sprintf(`{"total":"1","items":[{"meta":{"UUID":"accepted-job","kind":"STATS","createdAt":%q,"request":{"campaigns":["42"],"dateFrom":%q,"dateTo":%q,"groupBy":"NO_GROUP_BY"}}}]}`, created.Format(time.RFC3339Nano), date, date)
			}
		case "/api/client/statistics/accepted-job":
			body = `{"state":"OK"}`
		case "/api/client/statistics/report":
			downloads++
			if downloads == 1 {
				code = http.StatusNotFound
			}
			body = "SKU;Показы;Клики;Расход;Заказы;Выручка\n"
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	load := func() adsReportView {
		view, err := settings.loadAdsReport(t.Context(), ep, id, "42", date, date, func() time.Time { return created })
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	if diskFailure {
		_, err := settings.loadAdsReport(t.Context(), ep, id, "42", date, date, func() time.Time { return created })
		if err == nil {
			t.Fatal("write error expected")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".intent", path); err != nil {
			t.Fatal(err)
		}
	} else if !load().Pending {
		t.Fatal("uncertain POST must remain pending")
	}
	settings = &folderSettings{path: settings.path, cfg: settings.snapshot().cfg, tokens: settings.tokens}
	if !load().Pending {
		t.Fatal("empty list must remain pending")
	}
	listed = true
	if !load().Pending {
		t.Fatal("download 404 must remain pending")
	}
	if job, err := readAdsPending(path); err != nil || job == nil || job.UUID != "accepted-job" {
		t.Fatalf("UUID lost: %v, %v", job, err)
	}
	if load().Pending || submits != 1 || downloads != 2 {
		t.Fatalf("submits=%d, downloads=%d", submits, downloads)
	}
}

func TestOzonAdsAccountLockAcrossSettings(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-lock"
	const date = "2026-11-01"
	addAdsTestConnection(t, settings, id)
	other := &folderSettings{path: settings.path, cfg: settings.snapshot().cfg, tokens: settings.tokens}
	entered, release := make(chan struct{}), make(chan struct{})
	var submits atomic.Int32
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign":
			body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"}]}`
		case "/api/client/statistics":
			submits.Add(1)
			close(entered)
			<-release
			body = `{"UUID":"job"}`
		case "/api/client/statistics/job":
			body = `{"state":"IN_PROGRESS"}`
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := settings.loadAdsReport(ctx, ep, id, "42", date, date, time.Now); first <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	locked, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if _, err := other.loadAdsReport(locked, ep, id, "42", date, "2026-11-02", time.Now); err == nil {
		t.Fatal("concurrent process must wait for account lock")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	view, err := other.loadAdsReport(t.Context(), ep, id, "42", date, "2026-11-02", time.Now)
	if err != nil || !view.Pending || view.To != date || submits.Load() != 1 {
		t.Fatalf("pending=%+v, submits=%d, err=%v", view, submits.Load(), err)
	}
}

func TestOzonAdsCheckNeverSubmitsWhenPendingMissing(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-no-submit"
	addAdsTestConnection(t, settings, id)
	ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request: %s", req.URL.Path)
		return nil, nil
	})}}
	if _, err := settings.loadAdsReportMode(t.Context(), ep, id, "42", "2026-11-01", "2026-11-01", time.Now, true); err == nil {
		t.Fatal("no pending job must stop the check")
	}
}

func TestOzonAdsSubmitRejectionReleasesIntent(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			settings, _, _ := newSourcesSettings(t)
			const id = "ozads-rejected"
			addAdsTestConnection(t, settings, id)
			submissions := 0
			ep := checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
				status, body := http.StatusOK, ""
				switch req.URL.Path {
				case "/api/client/token":
					body = `{"access_token":"fixture"}`
				case "/api/client/campaign":
					body = `{"list":[{"id":"42","advObjectType":"SKU","paymentType":"CPC"}]}`
				case "/api/client/statistics":
					submissions++
					status = code
				default:
					t.Fatal("unexpected request")
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			for range 2 {
				if _, err := settings.loadAdsReport(t.Context(), ep, id, "42", "2026-11-01", "2026-11-01", time.Now); err == nil {
					t.Fatal("explicit rejection was not surfaced")
				}
				if job, err := readAdsPending(settings.adsPendingPath("test-client")); err != nil || job != nil {
					t.Fatal("explicit rejection blocked subsequent report")
				}
			}
			if submissions != 2 {
				t.Fatalf("got %d POSTs", submissions)
			}
		})
	}
}
