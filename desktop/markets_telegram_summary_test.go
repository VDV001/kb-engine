package main

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestOzonTelegramSummaryUsesOnlyNewSignalsAndSurvivesRestart(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	window := markets.AttentionWindow{From: "2026-01-01", To: "2026-01-09", LoadedAt: now}
	ad := markets.AttentionItem{Kind: markets.AttentionNoOrders, SKU: "101", Campaign: "campaign", Window: window}
	stock := markets.AttentionItem{Kind: markets.AttentionLowStock, SKU: "202", Stock: new(float64(0)), Window: window}
	report := markets.AttentionResult{Ads: markets.AttentionReady, Shop: markets.AttentionReady, Items: []markets.AttentionItem{ad, stock, stock}}
	applied := markets.PlanAttentionNotification(report, "shop", "ads", nil)
	seen := map[string]bool{applied.Keys[0]: true}
	batch := markets.PlanAttentionNotification(report, "shop", "ads", seen)
	cfg := desktopconfig.OzonTelegram{ShopID: "shop", AdsID: "ads", Summaries: map[string]desktopconfig.OzonTelegramSummary{
		"expired": {ExpiresAt: now},
	}}
	ref := stageOzonTelegramSummary(&cfg, batch, now)
	if len(cfg.Summaries) != 1 {
		t.Fatalf("expired summary was retained: %+v", cfg.Summaries)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	settings := &folderSettings{path: path}
	settings.publish()
	desk := &ozonTelegramDesk{settings: settings}
	if err := desk.writeDelivery(cfg); err != nil {
		t.Fatal(err)
	}
	reopened, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	settings = &folderSettings{path: path, cfg: reopened}
	settings.publish()
	desk = &ozonTelegramDesk{settings: settings, now: func() time.Time { return now }}
	got, err := desk.summary(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.ShopID != "shop" || got.AdsID != "" || len(got.Items) != 1 || got.Items[0].SKU != stock.SKU ||
		!got.Items[0].Window.LoadedAt.Equal(window.LoadedAt) {
		t.Fatalf("summary reopened a different source: %+v", got)
	}
	now = now.Add(ozonTelegramKeep)
	if _, err := desk.summary(ref); err == nil {
		t.Fatal("expired reference still resolves")
	}
}

func TestOzonPhoneHandoffUsesOnlyTheSavedServer(t *testing.T) {
	const ref = "0123456789abcdef0123456789abcdef"
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	settings := &folderSettings{cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{
		Summaries: map[string]desktopconfig.OzonTelegramSummary{
			ref: {ServerID: "original", ExpiresAt: now.Add(time.Minute)},
		},
	}}}
	settings.publish()
	a := &App{ozonTelegram: &ozonTelegramDesk{settings: settings, now: func() time.Time { return now }}}
	if open := a.preparePhoneOzonSummary("other", ref); open != nil {
		t.Fatal("accepted a summary on another server")
	}
	open := a.preparePhoneOzonSummary("original", ref)
	if open == nil {
		t.Fatal("did not accept the saved summary")
	}
	if got := a.TakeOzonHandoff().SummaryID; got != "" {
		t.Fatalf("opened before claim: %q", got)
	}
	open()
	if got := a.TakeOzonHandoff().SummaryID; got != ref {
		t.Fatalf("opened %q, want %q", got, ref)
	}
	now = now.Add(time.Minute)
	if open := a.preparePhoneOzonSummary("original", ref); open != nil {
		t.Fatal("accepted an expired summary")
	}
}

func TestOzonTelegramCheckSavesLocalSourceBeforeSendingHTTPSLink(t *testing.T) {
	const seller, server = "fixture-seller", "fixture-server"
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "config.json")
	tokens := &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}
	settings := &folderSettings{path: path, tokens: tokens, cfg: desktopconfig.Config{
		Sources: []desktopconfig.Source{
			{ID: server, Kind: desktopconfig.KindServer, URL: "https://kb.fixture.test/", Enabled: true},
		},
		OzonTelegram: desktopconfig.OzonTelegram{Enabled: true, ChatID: 42, ShopID: seller, LinkServerID: server},
	}}
	settings.publish()
	calls := 0
	desk := &ozonTelegramDesk{settings: settings, now: func() time.Time { return now },
		evaluate: func(time.Time, string, string) attentionView {
			return attentionView{Shop: markets.AttentionReady, Items: []markets.AttentionItem{
				{Kind: markets.AttentionLowStock, SKU: "202", Window: markets.AttentionWindow{LoadedAt: now}},
			}}
		},
		send: func(context.Context, string, int64, string) error {
			t.Fatal("summary was sent without its configured link")
			return nil
		},
		sendWithLink: func(_ context.Context, _ string, _ int64, _, _ string, link string) error {
			calls++
			u, err := url.Parse(link)
			if err != nil || u.Scheme != "https" || u.Host != "kb.fixture.test" ||
				u.Path != "/m/ozon-summary.html" || u.RawQuery != "" || u.User != nil {
				t.Fatalf("unsafe summary destination: %v %v", u, err)
			}
			loaded, err := desktopconfig.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			entry, ok := loaded.OzonTelegram.Summaries[u.Fragment]
			if !ok || entry.ShopID != seller || entry.ServerID != server || len(entry.Items) != 1 || entry.Items[0].SKU != "202" {
				t.Fatalf("source data was not recorded before sending: %+v", entry)
			}
			return nil
		},
	}
	desk.check(t.Context())
	desk.check(t.Context())
	if calls != 1 {
		t.Fatalf("summary sent %d times", calls)
	}
}

func TestOzonTelegramSendNowDoesNotEnableAutomaticDelivery(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	f := &folderSettings{path: filepath.Join(t.TempDir(), "config.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{
		Sources:      []desktopconfig.Source{{ID: "server", Kind: desktopconfig.KindServer, URL: "https://kb.fixture.test/", Enabled: true}},
		OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42, ShopID: "seller", LinkServerID: "server", DailyTime: "23:00", TimeZone: "UTC"},
	}}
	f.publish()
	calls := 0
	d := &ozonTelegramDesk{settings: f, now: func() time.Time { return now }, evaluate: func(time.Time, string, string) attentionView {
		return attentionView{Shop: markets.AttentionReady, Items: []markets.AttentionItem{{Kind: markets.AttentionLowStock, SKU: "fixture", Window: markets.AttentionWindow{LoadedAt: now}}}}
	}, send: func(_ context.Context, _ string, _ int64, msg string) error {
		if !strings.Contains(msg, "Новых сигналов") {
			t.Fatal("expected empty digest")
		}
		calls++
		return nil
	}, sendWithLink: func(_ context.Context, _ string, _ int64, _, _ string, link string) error {
		calls++
		u, err := url.Parse(link)
		if err != nil || u.Host != "kb.fixture.test" || u.Fragment == "" {
			t.Fatalf("invalid link: %v", err)
		}
		return nil
	}}
	a := &App{ctx: t.Context(), ozonTelegram: d}
	d.check(t.Context())
	if calls != 0 {
		t.Fatal("disabled subscription sent automatically")
	}
	if err := a.MarketsOzonTelegramSendNow(0); err != nil || calls != 1 {
		t.Fatalf("manual send: %v, %d", err, calls)
	}
	if d.config().Enabled {
		t.Fatal("manual send enabled automatic delivery")
	}
	if err := a.MarketsOzonTelegramSendNow(0); err != nil || calls != 2 {
		t.Fatalf("duplicate send: %v, %d", err, calls)
	}
}

func TestOzonManualEmptyStatusDoesNotChangeSubscription(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	f := &folderSettings{path: filepath.Join(t.TempDir(), "config.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42, ShopID: "seller", LinkServerID: "server"}}}
	f.publish()
	calls := 0
	d := &ozonTelegramDesk{settings: f, now: func() time.Time { return now }, evaluate: func(time.Time, string, string) attentionView { return attentionView{Shop: markets.AttentionReady} }, send: func(_ context.Context, _ string, _ int64, message string) error {
		calls++
		if !strings.Contains(message, "Новых сигналов") {
			t.Errorf("message = %q", message)
		}
		return nil
	}}
	a := &App{ctx: t.Context(), ozonTelegram: d}
	if err := a.MarketsOzonTelegramSendNow(0); err != nil || calls != 1 || d.config().Enabled {
		t.Fatalf("manual empty: %v, calls %d", err, calls)
	}
	d.check(t.Context())
	if calls != 1 {
		t.Fatal("automatic duplicate")
	}
}
