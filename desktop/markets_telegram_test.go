package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

func TestOzonTelegramOptInTestAndPersistentDedupe(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "config.json")
	f := &folderSettings{path: path, tokens: &fakeTokens{m: map[string]string{}}, cfg: desktopconfig.Config{
		Connections: []desktopconfig.Connection{{ID: "oz-testads", Kind: desktopconfig.ConnOzonAds, Name: "Реклама", Account: "test", Enabled: true}},
	}}
	f.publish()
	var messages []string
	send := func(_ context.Context, token string, chat int64, message string) error {
		if token != "123:fixture" || chat != -100123 {
			t.Fatalf("unexpected destination")
		}
		messages = append(messages, message)
		return nil
	}
	report := adsReportView{Model: "CPC", Campaign: "test-campaign", From: "2026-01-01", To: "2026-01-09", LoadedAt: now,
		Rows: []adsProduct{{SKU: "test-sku", Spend: "100.00", Orders: new(uint64(0))}}}
	const adsID = "oz-testads"
	if err := f.saveAdsReport(adsID, report); err != nil {
		t.Fatal(err)
	}
	desk := &ozonTelegramDesk{settings: f, send: send, evaluate: (&App{settings: f}).ozonAttentionAt, now: func() time.Time { return now }}
	input := telegramSettingsInput{ChatID: "-100123", Token: "123:fixture", AdsID: adsID}
	if err := desk.save(input); err != nil {
		t.Fatal(err)
	}
	desk.check(t.Context())
	if len(messages) != 0 {
		t.Fatal("automatic send while disabled")
	}
	if err := desk.test(t.Context()); err != nil || len(messages) != 1 || strings.Contains(messages[0], "test-sku") {
		t.Fatalf("test send: %v / %v", err, messages)
	}
	input.Enabled, input.Token = true, ""
	if err := desk.save(input); err != nil {
		t.Fatal(err)
	}
	desk.check(t.Context())
	desk.check(t.Context())
	cfg, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	f = &folderSettings{path: path, cfg: cfg, tokens: f.tokens}
	f.publish()
	reopened := &ozonTelegramDesk{settings: f, send: send, evaluate: (&App{settings: f}).ozonAttentionAt, now: desk.now}
	reopened.check(t.Context())
	if len(messages) != 2 || strings.Contains(messages[1], "test-sku") || !strings.Contains(messages[1], "CPC") {
		t.Fatalf("automatic sends: %v", messages)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "123:fixture") {
		t.Fatalf("config read or secret leak: %v", err)
	}

	reopened.send = func(context.Context, string, int64, string) error {
		messages = append(messages, "attempt")
		return errors.New("timeout")
	}
	report.To = "2026-01-08"
	if err := f.saveAdsReport(adsID, report); err != nil {
		t.Fatal(err)
	}
	reopened.check(t.Context())
	reopened.check(t.Context())
	if len(messages) != 3 || reopened.view().LastError == "" {
		t.Fatalf("uncertain outcome must stay visible and not retry: %v", messages)
	}
	report.Campaign = "new-campaign"
	if err := f.saveAdsReport(adsID, report); err != nil {
		t.Fatal(err)
	}
	f.path = filepath.Join(path, "blocked")
	reopened.evaluate = desk.evaluate // read the snapshot from the original config directory
	reopened.check(t.Context())
	f.path = path
	if len(messages) != 3 || !strings.Contains(reopened.view().CheckStatus, "журнал") {
		t.Fatalf("delivery without durable reservation: %v", messages)
	}

	input.Enabled = false
	if err := reopened.save(input); err != nil {
		t.Fatal(err)
	}
	reopened.check(t.Context())
	if len(messages) != 3 {
		t.Fatalf("automatic send after disabling: %v", messages)
	}
}

func TestOzonTelegramChecksAtStartupAndOnTicksUntilCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &folderSettings{cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{
		Enabled: true, ChatID: 42, ShopID: "shop",
	}}}
	ticks := make(chan time.Time, 3)
	ticks <- time.Time{}
	ticks <- time.Time{}
	ticks <- time.Time{}
	close(ticks)

	start := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	var checked []time.Time
	desk := &ozonTelegramDesk{settings: f, now: func() time.Time {
		return start.Add(time.Duration(len(checked)) * ozonTelegramEvery)
	}, evaluate: func(now time.Time, shop, ads string) attentionView {
		if shop != "shop" || ads != "" {
			t.Fatalf("evaluated unexpected sources: %q / %q", shop, ads)
		}
		checked = append(checked, now)
		if len(checked) == 3 {
			cancel()
		}
		return attentionView{}
	}}
	desk.run(ctx, ticks)
	if len(checked) != 3 || !checked[0].Equal(start) || checked[2].Sub(checked[0]) != 30*time.Minute {
		t.Fatalf("check times: %v", checked)
	}
}
