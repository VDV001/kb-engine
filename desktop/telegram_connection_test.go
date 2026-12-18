package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

func TestTelegramConnectionLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	tokens := &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}
	f := &folderSettings{path: path, tokens: tokens, cfg: desktopconfig.Config{
		OzonTelegram: desktopconfig.OzonTelegram{
			ChatID: -100123, Enabled: true, ShopID: "shop",
			Seen:      map[string]time.Time{"old": time.Now()},
			Summaries: map[string]desktopconfig.OzonTelegramSummary{"old": {}},
		},
	}}
	f.publish()
	d := &ozonTelegramDesk{settings: f}
	view := d.connectionView()
	if !view.HasToken || view.ChatID != "-100123" {
		t.Fatalf("legacy connection: %+v", view)
	}
	if err := d.saveConnection(telegramConnectionInput{ChatID: "-100123"}); err != nil {
		t.Fatal(err)
	}
	if cfg := d.config(); !cfg.Enabled || len(cfg.Seen) != 1 {
		t.Fatal("unchanged credentials reset subscription")
	}
	calls := 0
	d.send = func(_ context.Context, token string, chat int64, message string) error {
		calls++
		if token != "123:fixture" || chat != -100123 || message != ozonTelegramTest {
			t.Fatal("unexpected legacy destination")
		}
		return errors.New("чат недоступен")
	}
	if err := d.test(t.Context()); err == nil || calls != 1 {
		t.Fatal("test error not exposed")
	}
	cfg, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TelegramDestination().TestError != "чат недоступен" {
		t.Fatal("test failure not saved")
	}
	f.path = filepath.Join(path, "blocked")
	if err := d.saveConnection(telegramConnectionInput{ChatID: "-200123", Token: "789:fixture"}); err == nil {
		t.Fatal("expected config write failure")
	}
	f.path = path
	if token, err := tokens.Get(ozonTelegramAccount); err != nil || token != "123:fixture" {
		t.Fatal("keychain rollback failed")
	}
	if cfg := d.config(); cfg.ChatID != -100123 || !cfg.Enabled || len(cfg.Seen) != 1 {
		t.Fatal("failed save changed delivery settings")
	}
	if err := d.saveConnection(telegramConnectionInput{ChatID: "-100123", Token: "456:fixture"}); err != nil {
		t.Fatal(err)
	}
	if cfg := d.config(); cfg.Enabled || cfg.Seen != nil || cfg.Summaries != nil {
		t.Fatal("token change did not isolate subscription")
	}
	if d.connectionView().LastError != "" {
		t.Fatal("old test error carried over")
	}
	if err := d.saveConnection(telegramConnectionInput{ChatID: "-200123"}); err != nil {
		t.Fatal(err)
	}
	d.send = func(_ context.Context, token string, chat int64, message string) error {
		if token != "456:fixture" || chat != -200123 {
			t.Fatal("wrong common destination")
		}
		return nil
	}
	if err := d.test(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d.config().Enabled || d.view().ChatID != "-200123" {
		t.Fatal("test enabled subscription or legacy view lost destination")
	}
}

func TestTelegramConnectionProbeDoesNotSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	tokens := &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}
	f := &folderSettings{path: path, tokens: tokens, cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42, Enabled: true}}}
	f.publish()
	d := &ozonTelegramDesk{settings: f, send: func(_ context.Context, token string, chat int64, message string) error {
		if token != "456:fixture" || chat != 99 || message != ozonTelegramTest {
			t.Fatal("probe used wrong test destination")
		}
		return nil
	}}
	if err := d.probeConnection(t.Context(), telegramConnectionInput{ChatID: "99", Token: "456:fixture"}); err != nil {
		t.Fatal(err)
	}
	if got := d.config(); got.ChatID != 42 || !got.Enabled {
		t.Fatal("probe changed subscription")
	}
	if tokens.m[ozonTelegramAccount] != "123:fixture" {
		t.Fatal("probe changed saved token")
	}
}

func TestTelegramSubscriptionRejectsStaleRecipient(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	f := &folderSettings{path: path, tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{
		Connections:  []desktopconfig.Connection{{ID: "shop", Kind: desktopconfig.ConnOzon, Enabled: true}},
		OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42, Enabled: true, ShopID: "shop"},
	}}
	f.publish()
	d := &ozonTelegramDesk{settings: f}
	old := d.view().DestinationRevision
	if err := d.saveConnection(telegramConnectionInput{ChatID: "99"}); err != nil {
		t.Fatal(err)
	}
	if err := d.saveSubscription(telegramSettingsInput{Enabled: true, ShopID: "shop", DestinationRevision: old}, true); err == nil {
		t.Fatal("stale form enabled new recipient")
	}
	if cfg := d.config(); cfg.Enabled || cfg.ChatID != 99 {
		t.Fatalf("destination changed: %+v", cfg)
	}
	newRevision := d.view().DestinationRevision
	if err := d.saveSubscription(telegramSettingsInput{Enabled: true, ShopID: "shop", DestinationRevision: newRevision}, true); err != nil {
		t.Fatal(err)
	}
	if !d.config().Enabled {
		t.Fatal("explicit subscription opt-in was not saved")
	}
	// Older versions may update the mirrored ChatID while preserving unknown config fields.
	cfg := f.snapshot().cfg
	cfg.OzonTelegram.ChatID = 101
	got := cfg.TelegramDestination()
	if got.ChatID != 101 || got.Revision <= newRevision || got.TestStatus != "" {
		t.Fatalf("legacy destination ignored: %+v", got)
	}
}
