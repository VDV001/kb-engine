package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"encoding/json/v2"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/telegram"
	"github.com/daniil/kb-engine/internal/usecase/markets"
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
	if err := desk.saveConnection(telegramConnectionInput{ChatID: "-100123", Token: "123:fixture"}); err != nil {
		t.Fatal(err)
	}
	input := telegramSettingsInput{ChatID: "-100123", AdsID: adsID, DestinationRevision: desk.view().DestinationRevision}
	if err := desk.saveSubscription(input, true); err != nil {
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
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := &folderSettings{cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{
			Enabled: true, ChatID: 42, ShopID: "shop",
		}}}
		start := time.Now()
		var checked []time.Time
		desk := &ozonTelegramDesk{settings: f, now: time.Now, evaluate: func(now time.Time, shop, ads string) attentionView {
			if shop != "shop" || ads != "" {
				t.Fatalf("evaluated unexpected sources: %q / %q", shop, ads)
			}
			checked = append(checked, now)
			if len(checked) == 3 {
				cancel()
			}
			return attentionView{}
		}}
		desk.run(ctx, time.Tick(time.Minute))
		if len(checked) != 3 || !checked[0].Equal(start) ||
			checked[1].Sub(start) != 15*time.Minute || checked[2].Sub(start) != 30*time.Minute {
			t.Fatalf("instant check times: %v", checked)
		}
	})
}

func TestOzonTelegramDailyScheduleAndPersistentAttempt(t *testing.T) {
	const adsID = "oz-testads"
	now := time.Date(2026, 1, 10, 3, 29, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "config.json")
	tokens := &fakeTokens{m: map[string]string{}}
	f := &folderSettings{path: path, tokens: tokens, cfg: desktopconfig.Config{
		Connections: []desktopconfig.Connection{{ID: adsID, Kind: desktopconfig.ConnOzonAds, Name: "Реклама", Account: "fixture", Enabled: true}},
	}}
	f.publish()
	var sent []string
	phase := "first"
	evaluate := func(time.Time, string, string) attentionView {
		return attentionView{AttentionResult: markets.AttentionResult{Ads: markets.AttentionReady, Items: []markets.AttentionItem{
			{Kind: markets.AttentionNoOrders, SKU: phase},
		}}}
	}
	newDesk := func(settings *folderSettings) *ozonTelegramDesk {
		return &ozonTelegramDesk{settings: settings, evaluate: evaluate, now: func() time.Time { return now },
			send: func(_ context.Context, _ string, _ int64, message string) error {
				sent = append(sent, message)
				return errors.New("unconfirmed network outcome")
			}}
	}
	desk := newDesk(f)
	var input telegramSettingsInput
	if err := json.Unmarshal([]byte(`{"enabled":true,"adsId":"oz-testads","chatId":"42","token":"123:fixture","dailyTime":"08:30","timeZone":"Asia/Yekaterinburg"}`), &input); err != nil {
		t.Fatal(err)
	}
	if err := desk.save(input); err != nil {
		t.Fatal(err)
	}
	desk.check(t.Context())
	if len(sent) != 0 {
		t.Fatalf("sent before 08:30 local: %v", sent)
	}
	now = now.Add(time.Minute)
	desk.check(t.Context())
	if len(sent) != 1 || !strings.Contains(sent[0], "Дневная сводка") ||
		!strings.Contains(sent[0], "Маркеты → Ozon → Что проверить сегодня") {
		t.Fatalf("expected one actionable summary: %v", sent)
	}
	cfg, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	f = &folderSettings{path: path, cfg: cfg, tokens: tokens}
	f.publish()
	desk = newDesk(f)
	raw, err := json.Marshal(desk.view())
	if err != nil || !strings.Contains(string(raw), `"dailyTime":"08:30"`) ||
		!strings.Contains(string(raw), `"timeZone":"Asia/Yekaterinburg"`) {
		t.Fatalf("daily schedule did not round-trip: %s, %v", raw, err)
	}
	phase = "second"
	now = now.Add(time.Hour)
	desk.check(t.Context())
	if len(sent) != 1 {
		t.Fatalf("sent again on the same local day: %v", sent)
	}
	now = now.AddDate(0, 0, 1)
	desk.check(t.Context())
	if len(sent) != 2 {
		t.Fatalf("expected a summary after the next local deadline: %v", sent)
	}
}

func TestOzonTelegramDailySummarySurvivesExplicitRejection(t *testing.T) {
	const adsID = "oz-testads"
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "config.json")
	tokens := &fakeTokens{m: map[string]string{}}
	f := &folderSettings{path: path, tokens: tokens, cfg: desktopconfig.Config{
		Connections: []desktopconfig.Connection{{ID: adsID, Kind: desktopconfig.ConnOzonAds, Name: "Реклама", Account: "fixture", Enabled: true}},
	}}
	f.publish()
	var calls int
	allowed := false
	client := telegram.Client{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		status, body := http.StatusForbidden, `{"ok":false}`
		if allowed {
			status, body = http.StatusOK, `{"ok":true}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	newDesk := func(settings *folderSettings) *ozonTelegramDesk {
		return &ozonTelegramDesk{settings: settings, now: func() time.Time { return now }, send: client.SendMessage,
			evaluate: func(time.Time, string, string) attentionView {
				return attentionView{
					Ads:   markets.AttentionReady,
					Items: []markets.AttentionItem{{Kind: markets.AttentionNoOrders, SKU: "101"}},
				}
			}}
	}
	desk := newDesk(f)
	input := telegramSettingsInput{Enabled: true, AdsID: adsID, ChatID: "42", Token: "123:fixture", DailyTime: "08:30", TimeZone: "UTC"}
	if err := desk.save(input); err != nil {
		t.Fatal(err)
	}
	desk.check(t.Context())
	cfg, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(cfg.OzonTelegram.Seen) != 0 || !strings.Contains(cfg.OzonTelegram.LastError, "HTTP 403") {
		t.Fatalf("rejected summary consumed the slot or lost the reason: calls=%d delivery=%+v", calls, cfg.OzonTelegram)
	}
	f = &folderSettings{path: path, cfg: cfg, tokens: tokens}
	f.publish()
	desk = newDesk(f)
	allowed = true
	desk.check(t.Context())
	if calls != 1 {
		t.Fatalf("rejected delivery retried before the user checked the chat: calls=%d", calls)
	}
	if err := desk.test(t.Context()); err != nil {
		t.Fatal(err)
	}
	desk.check(t.Context())
	desk.check(t.Context())
	if calls != 3 || desk.view().LastError != "" || desk.view().LastSent == "" {
		t.Fatalf("want initial rejection, one test and one confirmed summary: calls=%d view=%+v", calls, desk.view())
	}
}

func TestOzonTelegramCancellationBeforeDispatchReleasesDailySlot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	tokens := &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}
	settings := &folderSettings{path: path, tokens: tokens, cfg: desktopconfig.Config{
		OzonTelegram: desktopconfig.OzonTelegram{
			Enabled: true, AdsID: "oz-testads", ChatID: 42, DailyTime: "08:30", TimeZone: "UTC",
			Seen: map[string]time.Time{"prior": now.Add(time.Hour)},
		},
	}}
	settings.publish()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	client := telegram.Client{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			cancel()
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"2"}},
				Body: io.NopCloser(strings.NewReader(`{"ok":false}`))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}}
	newDesk := func(settings *folderSettings) *ozonTelegramDesk {
		return &ozonTelegramDesk{settings: settings, now: func() time.Time { return now }, send: client.SendMessage,
			evaluate: func(time.Time, string, string) attentionView {
				return attentionView{
					Ads:   markets.AttentionReady,
					Items: []markets.AttentionItem{{Kind: markets.AttentionNoOrders, SKU: "101"}},
				}
			}}
	}
	newDesk(settings).check(ctx)
	got, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || got.OzonTelegram.AwaitingDeliveryCheck || got.OzonTelegram.LastError != "" ||
		len(got.OzonTelegram.Seen) != 1 || got.OzonTelegram.Seen["prior"].IsZero() {
		t.Fatalf("cancellation left delivery blocked: calls=%d delivery=%+v", calls, got.OzonTelegram)
	}
	reopened := &folderSettings{path: path, tokens: tokens, cfg: got}
	reopened.publish()
	desk := newDesk(reopened)
	desk.check(t.Context())
	desk.check(t.Context())
	if calls != 2 || !desk.config().LastSent.Equal(now) {
		t.Fatalf("want one confirmed summary after restart: calls=%d delivery=%+v", calls, desk.config())
	}
}

func TestOzonTelegramRejectsInvalidDailySettings(t *testing.T) {
	f := &folderSettings{path: filepath.Join(t.TempDir(), "config.json")}
	f.publish()
	desk := &ozonTelegramDesk{settings: f}
	for _, payload := range []string{
		`{"dailyTime":"8:30","timeZone":"UTC"}`,
		`{"dailyTime":"24:00","timeZone":"UTC"}`,
		`{"dailyTime":"08:30","timeZone":"Local"}`,
		`{"dailyTime":"08:30","timeZone":"Invalid/Zone"}`,
		`{"dailyTime":"08:30"}`,
		`{"timeZone":"UTC"}`,
	} {
		var input telegramSettingsInput
		if err := json.Unmarshal([]byte(payload), &input); err != nil {
			t.Fatal(err)
		}
		if err := desk.save(input); err == nil {
			t.Errorf("invalid schedule accepted: %s", payload)
		}
	}
}

func manualSummaryApp(t *testing.T, report markets.AttentionResult, transport roundTripFunc) *App {
	t.Helper()
	cfg := desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42, ShopID: "seller", AdsID: "ads"}}
	f := &folderSettings{path: filepath.Join(t.TempDir(), "config.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: cfg}
	f.publish()
	client := telegram.Client{HTTP: &http.Client{Transport: transport}}
	return &App{ctx: t.Context(), ozonTelegram: &ozonTelegramDesk{settings: f, now: time.Now, send: client.SendMessage,
		evaluate: func(time.Time, string, string) attentionView { return attentionView{AttentionResult: report} }}}
}

func TestOzonManualPartialAndNoLink(t *testing.T) {
	var messages []string
	report := markets.AttentionResult{Shop: markets.AttentionReady, Ads: markets.AttentionStale, ShopIncomplete: 2,
		Items: []markets.AttentionItem{{Kind: markets.AttentionLowStock, SKU: "hidden-sku"}}}
	app := manualSummaryApp(t, report, func(req *http.Request) (*http.Response, error) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, body.Text)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	for range 2 {
		if err := app.MarketsOzonTelegramSendNow(0); err != nil {
			t.Fatal(err)
		}
	}
	if len(messages) != 2 || !strings.Contains(messages[0], "Мало остатков: 1") || !strings.Contains(messages[1], "Новых сигналов") {
		t.Fatalf("messages: %q", messages)
	}
	for _, msg := range messages {
		if strings.Contains(msg, "hidden-sku") || strings.Contains(msg, "CPC без заказов: 0") || !strings.Contains(msg, "отчёт устарел") || !strings.Contains(msg, "пропущено строк: 2") {
			t.Errorf("incomplete coverage: %s", msg)
		}
	}
	if cfg := app.ozonTelegram.config(); cfg.Enabled || len(cfg.Summaries) != 0 || len(cfg.Seen) != 1 {
		t.Fatal("changed schedule, links or deduplication")
	}
}

func TestOzonManualDeliveryErrors(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		status     int
	}{
		{"rate limit", "HTTP 429", 429}, {"network", "не подтверждена", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			app := manualSummaryApp(t, markets.AttentionResult{Shop: markets.AttentionReady}, func(*http.Request) (*http.Response, error) {
				calls++
				if tc.status == 0 {
					return nil, errors.New("private-transport-detail")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"ok":false,"parameters":{"retry_after":60}}`))}, nil
			})
			app.ozonTelegram.settings.cfg.OzonTelegram.LinkServerID = "server"
			app.ozonTelegram.settings.publish()
			err := app.MarketsOzonTelegramSendNow(0)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-transport-detail") || calls != 1 || !app.ozonTelegram.config().LastSent.IsZero() {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestOzonManualNoReadyReport(t *testing.T) {
	app := manualSummaryApp(t, markets.AttentionResult{Shop: markets.AttentionMissing, Ads: markets.AttentionIncomplete}, func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected send")
		return nil, nil
	})
	if err := app.MarketsOzonTelegramSendNow(0); err == nil || !strings.Contains(err.Error(), "свежие") {
		t.Fatalf("wrong reason: %v", err)
	}
}

func TestOzonManualAmbiguousDeliveryKeepsWarning(t *testing.T) {
	calls := 0
	report := markets.AttentionResult{Shop: markets.AttentionReady, Items: []markets.AttentionItem{{Kind: markets.AttentionLowStock, SKU: "test"}}}
	app := manualSummaryApp(t, report, func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("timeout")
		}
		var body struct {
			Text string `json:"text"`
		}
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Text, "не подтверждена") || strings.Contains(body.Text, "Мало остатков: 1") {
			t.Errorf("wrong retry: %s", body.Text)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	if err := app.MarketsOzonTelegramSendNow(0); err == nil {
		t.Fatal("network error lost")
	}
	if err := app.MarketsOzonTelegramSendNow(0); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || app.ozonTelegram.view().LastError == "" {
		t.Fatal("previous warning lost")
	}
}

func TestOzonManualRateLimitRecovery(t *testing.T) {
	calls := 0
	app := manualSummaryApp(t, markets.AttentionResult{Shop: markets.AttentionReady}, func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"ok":false,"parameters":{"retry_after":60}}`))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	for range 2 {
		if err := app.MarketsOzonTelegramSendNow(0); err == nil || !strings.Contains(err.Error(), "429") {
			t.Fatalf("missing reason: %v", err)
		}
	}
	if calls != 1 {
		t.Fatal("dispatched while paused")
	}
	if err := app.ozonTelegram.test(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := app.MarketsOzonTelegramSendNow(0); err != nil || calls != 3 {
		t.Fatalf("recovery: %v %d", err, calls)
	}
}

func TestOzonManualUnconfirmedSurvivesNewSignal(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	report := markets.AttentionResult{Shop: markets.AttentionReady, Items: []markets.AttentionItem{{Kind: markets.AttentionLowStock, SKU: "a"}}}
	var messages []string
	app := manualSummaryApp(t, report, func(req *http.Request) (*http.Response, error) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, body.Text)
		if len(messages) == 1 {
			return nil, errors.New("timeout")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	desk := app.ozonTelegram
	desk.now = func() time.Time { return now }
	desk.evaluate = func(time.Time, string, string) attentionView { return attentionView{AttentionResult: report} }
	send := func() {
		t.Helper()
		if err := app.MarketsOzonTelegramSendNow(0); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.MarketsOzonTelegramSendNow(0); err == nil {
		t.Fatal("expected timeout")
	}
	now = now.Add(time.Hour)
	report.Items = append(report.Items, markets.AttentionItem{Kind: markets.AttentionLowStock, SKU: "b"})
	send()
	send()
	if !strings.Contains(messages[1], "Мало остатков: 1") || !strings.Contains(messages[2], "не подтверждена") || desk.view().LastError == "" {
		t.Fatalf("lost prior warning: %v", messages)
	}
	now = now.Add(ozonTelegramKeep - time.Hour)
	report.Items = nil
	send()
	if strings.Contains(messages[3], "не подтверждена") || desk.view().LastError != "" {
		t.Fatal("confirmed sends prolonged warning")
	}
}

func TestOzonManualUnconfirmedDuringSubscriptionChange(t *testing.T) {
	report := markets.AttentionResult{Shop: markets.AttentionReady, Items: []markets.AttentionItem{{Kind: markets.AttentionLowStock, SKU: "test"}}}
	var calls int
	app := manualSummaryApp(t, report, func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("timeout")
		}
		var body struct {
			Text string `json:"text"`
		}
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Text, "не подтверждена") || strings.Contains(body.Text, "Мало остатков: 1") {
			t.Error("lost warning or repeated signal")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	desk := app.ozonTelegram
	if err := app.MarketsOzonTelegramSendNow(0); err == nil {
		t.Fatal("expected timeout")
	}
	before := desk.config().UnconfirmedUntil
	if err := desk.saveSubscription(telegramSettingsInput{ShopID: "seller"}, true); err != nil {
		t.Fatal(err)
	}
	if before.IsZero() || !desk.config().UnconfirmedUntil.Equal(before) || desk.view().LastError == "" {
		t.Error("warning lost on source change")
	}
	if err := app.MarketsOzonTelegramSendNow(0); err != nil {
		t.Fatal(err)
	}
	if err := desk.saveConnection(telegramConnectionInput{ChatID: "99"}); err != nil {
		t.Fatal(err)
	}
	if !desk.config().UnconfirmedUntil.IsZero() || len(desk.config().Seen) != 0 {
		t.Fatal("new chat inherited delivery history")
	}
}
