package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

func TestProblemsTelegramDelivery(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	f := &folderSettings{path: filepath.Join(t.TempDir(), "settings.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42}}}
	f.publish()
	snapshot := problemsView{Total: 7, Level: levelError, Problems: []problem{{Level: levelError, Name: "SECRET", Path: "/SECRET", Detail: "SECRET"}}}
	var sent []string
	var sendErr error
	d := &ozonTelegramDesk{settings: f, now: func() time.Time { return now }, problems: func() problemsView { return snapshot }, send: func(_ context.Context, token string, chat int64, message string) error {
		if token != "123:fixture" || chat != 42 {
			t.Fatal("wrong destination")
		}
		sent = append(sent, message)
		return sendErr
	}}
	d.checkProblems(t.Context())
	if len(sent) != 0 {
		t.Fatal("enabled by default")
	}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	d.checkProblems(t.Context())
	d.checkProblems(t.Context())
	if len(sent) != 1 || strings.Contains(sent[0], "SECRET") || !strings.Contains(sent[0], "7") {
		t.Fatalf("unexpected messages: %v", sent)
	}
	snapshot.Total++
	sendErr = errors.New("SECRET raw error")
	d.checkProblems(t.Context())
	// Reload the persisted journal to model a restart after an uncertain delivery.
	reloaded, err := desktopconfig.Read(f.path)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = reloaded
	f.publish()
	d.checkProblems(t.Context())
	if len(sent) != 2 || strings.Contains(d.problemsView().Status, "SECRET") {
		t.Fatal("uncertain delivery retried or leaked")
	}
	snapshot = problemsView{}
	d.checkProblems(t.Context())
	d.checkProblems(t.Context())
	if len(sent) != 2 {
		t.Fatal("empty snapshot sent")
	}
	snapshot = problemsView{Total: 8, Level: levelError}
	sendErr = nil
	d.checkProblems(t.Context())
	if len(sent) != 3 {
		t.Fatal("recurrence was not sent")
	}
	if err := d.saveConnection(telegramConnectionInput{ChatID: "99"}); err != nil {
		t.Fatal(err)
	}
	if d.problemsView().Enabled || d.problemsView().LastSent != "" {
		t.Fatal("old destination state retained")
	}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true}); err == nil {
		t.Fatal("stale revision accepted")
	}
	d.checkProblems(t.Context())
	if len(sent) != 3 {
		t.Fatal("new destination auto-enabled")
	}
}

func TestProblemsTelegramDaily(t *testing.T) {
	now := time.Date(2026, 12, 18, 3, 59, 0, 0, time.UTC)
	f := &folderSettings{path: filepath.Join(t.TempDir(), "settings.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42}}}
	f.publish()
	total, calls := 1, 0
	d := &ozonTelegramDesk{settings: f, now: func() time.Time { return now }, problems: func() problemsView { return problemsView{Total: total, Level: levelWarn} }, send: func(context.Context, string, int64, string) error { calls++; return nil }}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true, DailyTime: "09:00", TimeZone: "Asia/Yekaterinburg"}); err != nil {
		t.Fatal(err)
	}
	d.checkProblems(t.Context())
	if calls != 0 {
		t.Fatal("before local time")
	}
	now = now.Add(time.Minute)
	d.checkProblems(t.Context())
	total++
	d.checkProblems(t.Context())
	if calls != 1 {
		t.Fatal("daily sent twice")
	}
	now = now.Add(24 * time.Hour)
	d.checkProblems(t.Context())
	if calls != 2 {
		t.Fatal("changed next day not sent")
	}
	now = now.Add(24 * time.Hour)
	d.checkProblems(t.Context())
	if calls != 2 {
		t.Fatal("identical next day sent")
	}
}

func TestProblemsFingerprintDifferentIdentitySameCount(t *testing.T) {
	a := problemsView{Total: 2, Level: levelError, Problems: []problem{{Source: "a", Level: levelError, Path: "/example/a"}, {Source: "b", Level: levelWarn, Path: "/example/b"}}}
	b := problemsView{Total: 2, Level: levelError, Problems: []problem{a.Problems[1], a.Problems[0]}}
	if aggregateProblems(a) != aggregateProblems(b) {
		t.Fatal("order affected snapshot identity")
	}
	b.Problems[0].Path = "/example/new"
	if aggregateProblems(a) == aggregateProblems(b) {
		t.Fatal("changed problem with equal counts ignored")
	}
	if strings.Contains(problemsMessage(aggregateProblems(a), false), "/example") {
		t.Fatal("private path leaked")
	}
}

func TestProblemsTelegramTokenChangeAndCanceledDelivery(t *testing.T) {
	f := &folderSettings{path: filepath.Join(t.TempDir(), "settings.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{OzonTelegram: desktopconfig.OzonTelegram{ChatID: 42}}}
	f.publish()
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	calls := 0
	d := &ozonTelegramDesk{settings: f, now: func() time.Time { return now }, problems: func() problemsView { return problemsView{Total: 1, Level: levelError} }, send: func(context.Context, string, int64, string) error {
		calls++
		if calls == 1 {
			return context.Canceled
		}
		return nil
	}}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	d.checkProblems(t.Context())
	d.checkProblems(t.Context())
	if calls != 2 || d.problemsView().LastSent == "" {
		t.Fatal("cancellation before dispatch should permit retry")
	}
	if err := d.saveConnection(telegramConnectionInput{ChatID: "42", Token: "456:fixture"}); err != nil {
		t.Fatal(err)
	}
	view := d.problemsView()
	if view.Enabled || view.DestinationRevision != 1 || view.LastSent != "" {
		t.Fatalf("token change did not invalidate consent: %+v", view)
	}
	d.checkProblems(t.Context())
	if calls != 2 {
		t.Fatal("sent after token change without consent")
	}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true, DestinationRevision: view.DestinationRevision}); err != nil {
		t.Fatal(err)
	}
	d.checkProblems(t.Context())
	if calls != 3 {
		t.Fatal("new destination did not get independently opted-in notification")
	}
}

func TestProblemsTelegramLegacyDestinationChangesTwice(t *testing.T) {
	f := &folderSettings{path: filepath.Join(t.TempDir(), "settings.json"), tokens: &fakeTokens{m: map[string]string{ozonTelegramAccount: "123:fixture"}}, cfg: desktopconfig.Config{Telegram: &desktopconfig.TelegramConnection{ChatID: 42, Revision: 7}, OzonTelegram: desktopconfig.OzonTelegram{ChatID: 99}}}
	f.publish()
	d := &ozonTelegramDesk{settings: f, now: time.Now}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true, DestinationRevision: 8}); err != nil {
		t.Fatal(err)
	}
	if f.cfg.Telegram.ChatID != 99 || f.cfg.Telegram.Revision != 8 {
		t.Fatal("legacy destination revision not persisted")
	}
	f.cfg.OzonTelegram.ChatID = 100
	f.publish()
	if d.problemsView().Enabled || d.problemsView().DestinationRevision != 9 {
		t.Fatal("second legacy change reused consent")
	}
	if err := d.saveProblems(problemsTelegramInput{Enabled: true, DestinationRevision: 8}); err == nil {
		t.Fatal("stale consent accepted")
	}
}
