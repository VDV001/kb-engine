package main

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOzonAdsReplacesCredentialsWithoutLosingHistory(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-rotation"
	addAdsTestConnection(t, settings, id)
	report := adsReportView{Campaign: "42", From: "2026-11-01", To: "2026-11-01", LoadedAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		Rows: []adsProduct{{SKU: "101", Clicks: 7, Spend: "12.34"}}}
	if err := settings.saveAdsReport(id, report); err != nil {
		t.Fatal(err)
	}
	if err := settings.saveAdsHistory(id, report); err != nil {
		t.Fatal(err)
	}
	before, _ := settings.snapshot().cfg.Connection(id)
	if _, err := settings.replaceOzonAdsSecret(t.Context(), adsCredentialsEndpoint(t), id, "rejected"); err == nil || !strings.Contains(err.Error(), "ключ Performance API") {
		t.Fatalf("expired credential must be rejected: %v", err)
	}
	if got, err := settings.tokens.Get(connKeyAccount(id)); err != nil || got != "test-secret" {
		t.Fatalf("failed verification changed the existing secret: %v", err)
	}
	row, err := settings.replaceOzonAdsSecret(t.Context(), adsCredentialsEndpoint(t), id, " new-secret ")
	if err != nil || row.ID != id || !row.OK {
		t.Fatalf("replacement: id = %q, ok = %v, err = %v", row.ID, row.OK, err)
	}
	after, found := settings.snapshot().cfg.Connection(id)
	if !found || after != before || len(settings.snapshot().cfg.Connections) != 1 {
		t.Fatalf("rotating the secret changed the cabinet: before %+v / after %+v", before, after)
	}
	if got, err := settings.tokens.Get(connKeyAccount(id)); err != nil || got != "new-secret" {
		t.Fatalf("the verified secret was not kept: %v", err)
	}
	last, err := settings.lastAdsReport(id)
	if err != nil || last == nil || len(last.Rows) != 1 || last.Rows[0].Spend != "12.34" {
		t.Fatalf("last report after rotation: %+v, err = %v", last, err)
	}
	app := &App{settings: settings}
	history, err := app.MarketsOzonAdsHistory(id, "42", "101")
	if err != nil || len(history.DailyResults) != 1 || history.DailyResults[0].Clicks != 7 {
		t.Fatalf("history after rotation: %+v, err = %v", history, err)
	}
}

func TestOzonAdsDuplicateClientIDOffersReplacement(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-existing"
	addAdsTestConnection(t, settings, id)
	if _, err := settings.addOzonAds(t.Context(), adsCredentialsEndpoint(t), "Второй кабинет", " test-client ", "new-secret"); err == nil || !strings.Contains(err.Error(), "Заменить ключ") {
		t.Fatalf("duplicate Client ID must suggest in-place replacement: %v", err)
	}
	if got, err := settings.tokens.Get(connKeyAccount(id)); err != nil || got != "test-secret" || len(settings.snapshot().cfg.Connections) != 1 {
		t.Fatalf("duplicate altered the original connection: %v", err)
	}
}

func TestOzonAdsReplacesCredentialsOnDisabledCabinet(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-disabled"
	addAdsTestConnection(t, settings, id)
	if err := settings.tokens.Delete(connKeyAccount(id)); err != nil {
		t.Fatal(err)
	}
	if err := newGoogleDesk(settings).SetEnabled(id, false); err != nil {
		t.Fatal(err)
	}
	row, err := settings.replaceOzonAdsSecret(t.Context(), adsCredentialsEndpoint(t), id, "new-secret")
	if err != nil || row.Enabled || row.OK || row.Status != "выключено" {
		t.Fatalf("restoring the missing key changed the disabled cabinet: %+v, err = %v", row, err)
	}
	if got, err := settings.tokens.Get(connKeyAccount(id)); err != nil || got != "new-secret" {
		t.Fatalf("the verified secret was not kept: %v", err)
	}
}

func TestOzonAdsReplacesCredentialsOnlyIfPriorKeyMatches(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const id = "ozads-concurrent"
	addAdsTestConnection(t, settings, id)
	endpoint := adsCredentialsEndpoint(t)
	transport := endpoint.HTTP.Transport
	checked := make(chan struct{})
	changed := make(chan struct{})
	endpoint.HTTP.Transport = ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/client/campaign" {
			close(checked)
			select {
			case <-changed:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return transport.RoundTrip(req)
	})
	result := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		_, err := settings.replaceOzonAdsSecret(ctx, endpoint, id, "new-secret")
		result <- err
	}()
	select {
	case <-checked:
	case err := <-result:
		t.Fatalf("replacement did not reach campaign validation: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := settings.tokens.Set(connKeyAccount(id), "newer-secret"); err != nil {
		t.Fatal(err)
	}
	close(changed)
	if err := <-result; err == nil || !strings.Contains(err.Error(), "изменилось при проверке") {
		t.Fatalf("expected rejection of a stale replacement, got %v", err)
	}
	if got, err := settings.tokens.Get(connKeyAccount(id)); err != nil || got != "newer-secret" {
		t.Fatalf("a stale replacement changed the newer credential: %v", err)
	}
}

func adsCredentialsEndpoint(t *testing.T) checkEndpoints {
	t.Helper()
	return checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, `{"list":[]}`
		switch req.URL.Path {
		case "/api/client/token":
			var credentials struct {
				Account string `json:"client_id"`
				Secret  string `json:"client_secret"`
			}
			if err := json.UnmarshalRead(req.Body, &credentials); err != nil {
				t.Fatal(err)
			}
			if credentials.Account != "test-client" {
				t.Errorf("replacement must verify the saved Client ID: %s", credentials.Account)
			}
			if credentials.Secret == "new-secret" {
				body = `{"access_token":"fixture"}`
			} else {
				status, body = http.StatusUnauthorized, `{}`
			}
		case "/api/client/campaign":
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
}
