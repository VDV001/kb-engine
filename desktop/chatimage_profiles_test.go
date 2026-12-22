package main

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

func TestChatImageNamedRoutes(t *testing.T) {
	a := imageChatFixture(t)
	legacy := a.settings.snapshot().cfg.Images
	if err := a.AddChatImageProfile("Первый", "vercel", "private-one"); err != nil {
		t.Fatal(err)
	}
	first := a.ChatImageProfiles().Selected
	if err := a.AddChatImageProfile("Второй", "vercel", "private-two"); err != nil {
		t.Fatal(err)
	}
	routes := a.ChatImageProfiles()
	if routes.Selected == first || len(routes.Items) != 3 {
		t.Fatalf("routes: %d", len(routes.Items))
	}
	second := routes.Selected
	const model = "google/gemini-3.1-flash-image"
	if err := a.SelectChatImage(first, model); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Images != legacy {
		t.Fatal("overwrote Markets route")
	}
	reopened := &App{ctx: t.Context(), settings: &folderSettings{path: a.settings.path, cfg: cfg, tokens: a.settings.tokens}}
	offer, err := reopened.ChatImageOffer()
	if err != nil || offer.Connection != "Первый" || offer.Model != model || len(offer.Sizes) != 0 {
		t.Fatalf("reopened: %v", err)
	}
	log := &memCalls{}
	var requests int
	hc := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Header.Get("Authorization") != "Bearer private-one" || req.URL.Host != "ai-gateway.vercel.sh" || req.URL.Path != "/v1/chat/completions" {
			t.Error("incorrect destination")
		}
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("private-one"))}, nil
	})}
	_, err = reopened.createChatImage(chatImageRequest{Ticket: offer.Ticket, Prompt: "test"}, hc, log)
	if err == nil || strings.Contains(err.Error(), "private-one") || requests != 1 || len(log.calls) != 1 || !strings.Contains(log.calls[0].Model(), "Первый") {
		t.Fatal("fallback, leaked or incorrectly billed")
	}
	if err := reopened.SelectChatImage(second, model); err != nil {
		t.Fatal(err)
	}
	next, err := reopened.ChatImageOffer()
	if err != nil || next.Connection != "Второй" {
		t.Fatal("missing second profile")
	}
	if err := reopened.SetChatImageProfileEnabled(second, false); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.createChatImage(chatImageRequest{Ticket: next.Ticket, Prompt: "test"}, hc, log); err == nil || requests != 1 {
		t.Fatal("old ticket was accepted")
	}
	if _, err := reopened.ChatImageOffer(); err == nil {
		t.Fatal("disabled route silently fell back")
	}
	if err := reopened.SelectChatImage("markets", legacy.Model); err != nil {
		t.Fatal(err)
	}
	restored, err := reopened.ChatImageOffer()
	if err != nil || restored.Model != legacy.Model {
		t.Fatal("legacy connection missing")
	}
	raw, err := os.ReadFile(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	view, err := json.Marshal(routes)
	if err != nil || strings.Contains(string(view)+string(raw), "private-") {
		t.Fatal("plaintext key escaped keychain")
	}
}

func TestChatImageProfileGuards(t *testing.T) {
	a := imageChatFixture(t)
	if err := a.AddChatImageProfile("Один", "openrouter", "example-a"); err != nil {
		t.Fatal(err)
	}
	id := a.ChatImageProfiles().Selected
	for _, input := range [][3]string{{" один ", "vercel", "other"}, {"Новый", "unknown", "sample"}, {"", "vercel", "sample"}, {"Три", "vercel", ""}} {
		if err := a.AddChatImageProfile(input[0], input[1], input[2]); err == nil {
			t.Fatal("accepted invalid profile")
		}
	}
	if err := a.SelectChatImage(id, "bytedance/seedream-4.5"); err == nil {
		t.Fatal("incompatible route")
	}
	if err := a.SelectChatImage("nonexistent", "m"); err == nil {
		t.Fatal("unknown route")
	}
	prev, err := a.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ReplaceChatImageKey(id, "example-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.createChatImage(chatImageRequest{Ticket: prev.Ticket, Prompt: "test"}, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("stale route dispatched")
		return nil, nil
	})}, &memCalls{}); !errors.Is(err, errImageRoute) {
		t.Fatal("key rotation must invalidate ticket")
	}
	tokens := a.settings.tokens.(*fakeTokens)
	n := len(tokens.m)
	tokens.fail = errors.New("private-failure")
	if err := a.AddChatImageProfile("Ошибка", "vercel", "example-c"); err == nil || strings.Contains(err.Error(), "private-failure") {
		t.Fatal("keychain failure not sanitized")
	}
	if len(tokens.m) != n || len(a.ChatImageProfiles().Items) != 2 {
		t.Fatal("partial profile persisted")
	}
}

func TestChatImageProfileRejectsReboundGateway(t *testing.T) {
	a := imageChatFixture(t)
	if err := a.AddChatImageProfile("Пример", "openrouter", "fixture"); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ChatImages.Profiles[0].Gateway = "vercel"
	if err := desktopconfig.Write(a.settings.path, cfg); err != nil {
		t.Fatal(err)
	}
	reopened := &App{ctx: t.Context(), settings: &folderSettings{path: a.settings.path, cfg: cfg, tokens: a.settings.tokens}}
	if offer, err := reopened.ChatImageOffer(); err == nil || offer.Ticket != "" {
		t.Fatal("accepted a credential for a different gateway")
	}
}

func TestChatImageStaleProfileCannotSendOrUndoDisable(t *testing.T) {
	a := imageChatFixture(t)
	if err := a.AddChatImageProfile("Первый", "openrouter", "fixture"); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	other := &App{ctx: t.Context(), settings: &folderSettings{path: a.settings.path, cfg: cfg, tokens: a.settings.tokens}}
	offer, err := other.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetChatImageProfileEnabled(cfg.ChatImages.Selected, false); err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("disabled key was used by stale window")
		return nil, errors.New("test")
	})}
	if _, err := other.createChatImage(chatImageRequest{Ticket: offer.Ticket, Prompt: "test"}, hc, &memCalls{}); !errors.Is(err, errImageRoute) {
		t.Error("stale ticket not rejected")
	}
	if err := other.AddChatImageProfile("Второй", "vercel", "fixture-two"); err == nil {
		t.Error("write from stale window accepted")
	}
	if err := other.settings.setImageSettings(cfg.Images.URL, cfg.Images.Model, ""); err == nil {
		t.Error("stale Markets write accepted")
	}
	got, err := desktopconfig.Read(a.settings.path)
	if err != nil || !got.ChatImages.Profiles[0].Disabled {
		t.Error("lost disable on disk")
	}
}

func TestChatImageFailedRotationKeepsOriginal(t *testing.T) {
	a := imageChatFixture(t)
	if err := a.AddChatImageProfile("Профиль", "vercel", "first-example"); err != nil {
		t.Fatal(err)
	}
	initial := a.settings.snapshot().cfg
	profile := initial.ChatImages.Profiles[0]
	store := a.settings.tokens.(*fakeTokens)
	store.fail = errors.New("private-detail")
	if err := a.ReplaceChatImageKey(profile.ID, "second-example"); err == nil || strings.Contains(err.Error(), "private-detail") {
		t.Fatal("bad rotation error")
	}
	stored, err := desktopconfig.Read(a.settings.path)
	if err != nil || !sameImageSettings(initial, stored) || !sameImageSettings(initial, a.settings.snapshot().cfg) {
		t.Fatal("failed rotation changed routing")
	}
	if store.m[chatImageAccount(profile)] != "first-example" {
		t.Fatal("original key lost")
	}
	if _, err := a.ChatImageOffer(); err != nil {
		t.Fatal("original profile no longer available")
	}
}

func TestChatImageOtherWindowCannotChangeInFlightRoute(t *testing.T) {
	a := imageChatFixture(t)
	if err := a.AddChatImageProfile("Пример", "openrouter", "fixture"); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	other := &App{ctx: t.Context(), settings: &folderSettings{path: a.settings.path, cfg: cfg, tokens: a.settings.tokens}}
	offer, err := a.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	otherOffer, err := other.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	var changes int
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		changes++
		if err := other.SetChatImageProfileEnabled(cfg.ChatImages.Selected, false); !errors.Is(err, errImageBusy) {
			t.Errorf("disabled during dispatch: %v", err)
		}
		if err := other.settings.setImageSettings("https://ai-gateway.vercel.sh/v1", "test", "different"); !errors.Is(err, errImageBusy) {
			t.Errorf("changed shared credential: %v", err)
		}
		if _, err := other.createChatImage(chatImageRequest{Ticket: otherOffer.Ticket, Prompt: "second"}, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Error("dispatched twice")
			return nil, errors.New("stop")
		})}, &memCalls{}); !errors.Is(err, errImageBusy) {
			t.Errorf("second dispatcher: %v", err)
		}
		return nil, errors.New("fixture")
	})}
	_, _ = a.createChatImage(chatImageRequest{Ticket: offer.Ticket, Prompt: "first"}, hc, &memCalls{})
	if changes != 1 {
		t.Fatal("expected exactly one request")
	}
	if err := other.SetChatImageProfileEnabled(cfg.ChatImages.Selected, false); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestChatImageFormatPersistsWithoutChangingRoute(t *testing.T) {
	a := imageChatFixture(t)
	original := a.settings.snapshot().cfg.Images
	offer, err := a.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	if a.SaveChatImageFormat(offer.Ticket, "2048x2048", "8K", 1) == nil {
		t.Fatal("invalid tier accepted")
	}
	if err = a.SaveChatImageFormat(offer.Ticket, "2048x2048", "4K", 1); err != nil {
		t.Fatal(err)
	}
	if a.chatImages.ticket != offer.Ticket {
		t.Fatal("ticket consumed by preference")
	}
	cfg, err := desktopconfig.Read(a.settings.path)
	if err != nil || cfg.Images != original {
		t.Fatal("changed Markets settings")
	}
	restarted := &App{ctx: t.Context(), settings: &folderSettings{path: a.settings.path, cfg: cfg, tokens: a.settings.tokens}}
	saved, err := restarted.ChatImageOffer()
	if err != nil || saved.Format == nil || saved.Format.Size != "2048x2048" || saved.Format.Resolution != "4K" {
		t.Fatal("format not restored")
	}
	if err = restarted.AddChatImageProfile("Second", "vercel", "second-test"); err != nil {
		t.Fatal(err)
	}
	if restarted.SaveChatImageFormat(saved.Ticket, "1728x2304", "2K", 1) == nil {
		t.Fatal("stale preference")
	}
	second, err := restarted.ChatImageOffer()
	if err != nil || second.Format != nil {
		t.Fatal("leaked into other profile")
	}
	if err = restarted.SelectChatImage("markets", original.Model); err != nil {
		t.Fatal(err)
	}
	back, err := restarted.ChatImageOffer()
	if err != nil || back.Format == nil || back.Format.Resolution != "4K" {
		t.Fatal("lost original format")
	}
	raw, err := os.ReadFile(a.settings.path)
	if err != nil || strings.Contains(string(raw), offer.Ticket) || strings.Contains(string(raw), "fixture-key") {
		t.Fatal("persisted credential or ticket")
	}
}

func TestChatImageFormatTwoWindows(t *testing.T) {
	a := imageChatFixture(t)
	cfg, err := desktopconfig.Read(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	b := &App{ctx: t.Context(), settings: &folderSettings{path: a.settings.path, cfg: cfg, tokens: a.settings.tokens}}
	one, err := a.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	two, err := b.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.SaveChatImageFormat(one.Ticket, "2048x2048", "4K", 1); err != nil {
		t.Fatal(err)
	}
	if err = b.SaveChatImageFormat(two.Ticket, "1728x2304", "2K", 2); err != nil {
		t.Fatal(err)
	}
	if err = a.SelectChatImage("markets", one.Model); err != nil {
		t.Fatal(err)
	}
	v, err := a.ChatImageOffer()
	if err != nil || v.Format == nil || v.Format.Size != "1728x2304" {
		t.Fatal("lost latest preferences")
	}
}

func TestChatImageFormatUnaffectedByUnrelatedSave(t *testing.T) {
	a := imageChatFixture(t)
	old, err := desktopconfig.Read(a.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	offer, err := a.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.SaveChatImageFormat(offer.Ticket, "2048x2048", "4K", 55); err != nil {
		t.Fatal(err)
	}
	old.Exclude = []string{"cache"}
	if err = desktopconfig.Write(a.settings.path, old); err != nil {
		t.Fatal(err)
	}
	current, err := a.ChatImageOffer()
	if err != nil || current.Format == nil || current.Format.Resolution != "4K" {
		t.Fatal("unrelated save erased the new format")
	}
}
