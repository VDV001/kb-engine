package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/domain"
)

const pickerID = "example/literal"

func pickerFixture(t *testing.T) (*App, *fakeTokens) {
	t.Helper()
	d, _, tokens, _ := newTestChatDesk(t)
	d.calls = nil
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Names: map[string]string{pickerID: "Example", "other/id": "Other"}}, nil
	}
	return &App{chat: d}, tokens
}

func pickerView(t *testing.T, a *App) modelsView {
	t.Helper()
	v, err := a.ChatModels()
	if err != nil || v.Scope == "" || v.Favorites == nil {
		t.Fatalf("picker: %+v, %v", v, err)
	}
	return v
}

func TestPickerRestartAndLiteralIDs(t *testing.T) {
	a, tokens := pickerFixture(t)
	d := a.chat
	const key = "fake-key-for-restart"
	c := desktopconfig.Chat{URL: pricesURL, Model: "Example", SecondModel: "Example", PhoneModels: []string{"Example"}}
	if err := d.SetSettings(c, key); err != nil {
		t.Fatal(err)
	}
	v := pickerView(t, a)
	if err := a.SetChatFavorite(v.Scope, "Example", true); err == nil {
		t.Fatal("alias granted an ID")
	}
	for range 2 {
		if err := a.SetChatFavorite(v.Scope, pickerID, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.SetChatSettings(desktopconfig.Chat{URL: pricesURL, Model: "Example", Voice: "Alex"}, ""); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(d.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(d.settings.path)
	if err != nil || strings.Contains(string(raw), key) || strings.Contains(v.Scope, key) {
		t.Fatal("credential exposed or config unreadable")
	}
	reopened := newChatDesk(&folderSettings{path: d.settings.path, cfg: cfg, tokens: tokens}, d.dir)
	reopened.calls, reopened.prices = nil, d.prices
	a = &App{chat: reopened}
	got := pickerView(t, a)
	if got.Scope != v.Scope || !slices.Equal(got.Favorites, []string{pickerID}) || got.Current != "Example" ||
		got.Second != "Example" || !slices.Equal(got.Phone, []string{"Example"}) {
		t.Fatal(got)
	}
	// Even a copied config carrying a valid revision belongs to another profile.
	copyApp, _ := pickerFixture(t)
	copyApp.chat.settings.cfg = cfg
	if copied := pickerView(t, copyApp); copied.Scope == got.Scope || len(copied.Favorites) != 0 {
		t.Fatal(copied)
	}
	if err := a.ChooseChatModel(got.Scope, pickerID); err != nil {
		t.Fatal(err)
	}
	got = pickerView(t, a)
	if got.Current != pickerID || got.Second != "Example" || !slices.Equal(got.Phone, []string{"Example"}) || phoneModelAllowed(reopened.config(), "other/id") {
		t.Fatal(got)
	}
}

func TestPickerLegacyProfileIsolation(t *testing.T) {
	a, _ := pickerFixture(t)
	b, _ := pickerFixture(t)
	v := pickerView(t, a)
	if v.Scope == pickerView(t, b).Scope || len(v.Favorites) != 0 {
		t.Fatal(v)
	}
	if err := b.SetChatFavorite(v.Scope, pickerID, true); err == nil {
		t.Fatal("foreign profile")
	}
	if err := a.SetChatFavorite(v.Scope, pickerID, true); err != nil {
		t.Fatal(err)
	}
	if got := pickerView(t, a); got.Scope != v.Scope || len(got.Favorites) != 1 {
		t.Fatal(got)
	}
}

func TestPickerConnectionChanges(t *testing.T) {
	a, _ := pickerFixture(t)
	const local = "http://127.0.0.1:11434/v1"
	c := desktopconfig.Chat{URL: local, Model: "local", SecondModel: "second", PhoneModels: []string{"phone"}}
	if err := a.chat.SetSettings(c, "old-account"); err != nil {
		t.Fatal(err)
	}
	for i, change := range []func() error{
		func() error { return a.SetChatSettings(c, "replacement-account") },
		func() error { return a.DisconnectChatKey(c.URL, c.Model) },
		func() error { return a.chat.SetSettings(c, "reconnected") },
		func() error { c.URL = "http://127.0.0.1:11434/v2"; return a.SetChatSettings(c, "") },
		func() error { c.URL = local; return a.chat.SetSettings(c, "") },
	} {
		before := pickerView(t, a)
		if err := a.SetChatFavorite(before.Scope, c.Model, true); err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if a.SetChatFavorite(before.Scope, "local", false) == nil || a.ChooseChatModel(before.Scope, "stale") == nil || a.ChooseChatModel("", "stale") == nil {
			t.Fatal("stale write")
		}
		after := pickerView(t, a)
		var favorites []string
		if i == 4 {
			favorites = []string{"local"}
		}
		if after.Scope == before.Scope || !slices.Equal(after.Favorites, favorites) || after.Current != "local" ||
			after.Second != "second" || !slices.Equal(after.Phone, []string{"phone"}) {
			t.Fatal(after)
		}
	}
	v := pickerView(t, a)
	if err := a.SetChatSettings(c, "reconnected"); err != nil {
		t.Fatal(err)
	}
	if after := pickerView(t, a); after.Scope != v.Scope || !slices.Equal(after.Favorites, v.Favorites) {
		t.Fatal(after)
	}
}

func TestPickerCustomFavoriteWithoutHistory(t *testing.T) {
	a, _ := pickerFixture(t)
	c := desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: pickerID}
	if err := a.SetChatSettings(c, ""); err != nil {
		t.Fatal(err)
	}
	v := pickerView(t, a)
	if err := a.SetChatFavorite(v.Scope, pickerID, true); err != nil {
		t.Fatal(err)
	}
	if err := a.ChooseChatModel(v.Scope, "other/id"); err != nil {
		t.Fatal(err)
	}
	v = pickerView(t, a)
	if !slices.ContainsFunc(v.All, func(m modelChoice) bool {
		return m.ID == pickerID && !m.Unavailable
	}) {
		t.Fatal(v)
	}
	if err := a.ChooseChatModel(v.Scope, pickerID); err != nil {
		t.Fatal(err)
	}
}

// Simulate a write that succeeded before the keychain's verification failed.
type pickerTokenWriteUncertain struct {
	tokenStore
	check func()
}

func (s pickerTokenWriteUncertain) Set(account, value string) error {
	s.check()
	if err := s.tokenStore.Set(account, value); err != nil {
		return err
	}
	return errors.New("test keychain verification failed")
}

func TestPickerBlocksUnconfirmedKeyAfterRestart(t *testing.T) {
	a, tokens := pickerFixture(t)
	d, f := a.chat, a.chat.settings
	old := d.config()
	next := old
	next.URL = "https://new.example/v1"
	if err := a.SetChatSettings(old, "test-old-key"); err != nil {
		t.Fatal(err)
	}
	v := pickerView(t, a)
	if err := a.SetChatFavorite(v.Scope, pickerID, true); err != nil {
		t.Fatal(err)
	}
	f.tokens = pickerTokenWriteUncertain{tokens, func() {
		intermediate, err := desktopconfig.Read(f.path)
		if err != nil || !intermediate.ChatKeyPending {
			t.Fatalf("guard must reach disk before keychain change: %v", err)
		}
	}}
	if err := a.SetChatSettings(next, "test-new-key"); !errors.Is(err, errChatKeyPending) {
		t.Fatalf("expected unfinished key change: %v", err)
	}
	onDisk, err := desktopconfig.Read(f.path)
	if err != nil || !onDisk.ChatKeyPending || onDisk.Chat.URL != old.URL {
		t.Fatalf("expected original configuration with pending flag: %v", err)
	}
	reopened := newChatDesk(&folderSettings{path: f.path, cfg: onDisk, tokens: tokens}, d.dir)
	reopened.calls, reopened.prices = nil, d.prices
	a = &App{chat: reopened}
	if key, err := reopened.modelKey(old); key != "" || !errors.Is(err, errChatKeyPending) {
		t.Fatal("the old address can use a key from an unfinished update")
	}
	if before := pickerView(t, a); before.Scope == v.Scope || len(before.Favorites) != 0 || a.ChatSettings().HasKey {
		t.Fatal(before)
	}
	if err := a.SetChatSettings(next, "test-new-key"); err != nil {
		t.Fatal(err)
	}
	if key, err := reopened.modelKey(old); key != "" || !errors.Is(err, errChatAddressChanged) {
		t.Fatal("a request holding the old address obtained the new key")
	}
	if key, err := reopened.modelKey(next); key != "test-new-key" || err != nil {
		t.Fatalf("could not finish the interrupted key change: %v", err)
	}
}

func TestPickerUnavailableAndAliasCollision(t *testing.T) {
	a, _ := pickerFixture(t)
	v := pickerView(t, a)
	if err := a.SetChatFavorite(v.Scope, pickerID, true); err != nil {
		t.Fatal(err)
	}
	a.chat.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{}, errors.New("offline")
	}
	for _, offline := range []bool{true, false} {
		if !offline {
			a.chat.prices = func(context.Context) (domain.ModelCatalog, error) {
				return domain.ModelCatalog{Names: map[string]string{"other/id": pickerID}}, nil
			}
		}
		got := pickerView(t, a)
		if got.Current != v.Current || !slices.Equal(got.Favorites, []string{pickerID}) ||
			!slices.ContainsFunc(got.All, func(m modelChoice) bool { return m.ID == pickerID && m.Unavailable }) ||
			a.ChooseChatModel(v.Scope, pickerID) == nil {
			t.Fatal(got)
		}
	}
	if err := a.SetChatFavorite(v.Scope, pickerID, false); err != nil {
		t.Fatal(err)
	}
	if got := pickerView(t, a); len(got.Favorites) != 0 || got.Current != v.Current {
		t.Fatal(got)
	}
}

func TestPickerPricesAndCapabilities(t *testing.T) {
	a, _ := pickerFixture(t)
	caps := domain.ModelCapabilities{Tools: true, ImageInput: true, StructuredOutput: true, Reasoning: true}
	catalog := domain.ModelCatalog{
		Names:        map[string]string{pickerID: "Example", "other/id": "Unknown"},
		Capabilities: map[string]domain.ModelCapabilities{pickerID: caps},
		Prices:       map[string]domain.ModelPrice{pickerID: price(t, "0", "1.25")},
		Tariffs: map[string]domain.ModelTariff{pickerID: {
			Input:  []domain.TokenTier{{Max: 5}, {Min: 5, Pico: 1}},
			Output: []domain.TokenTier{{Pico: 1_250_000}},
		}},
	}
	a.chat.prices = func(context.Context) (domain.ModelCatalog, error) { return catalog, nil }
	if err := a.SetChatModel(pickerID); err != nil {
		t.Fatal(err)
	}
	v := pickerView(t, a)
	m := v.Recent[0]
	if m.Capabilities != pickerCapabilities(caps) || !m.Tiered || m.InRange != "0–0.000001" || m.OutRange != "1.25" || m.In != "0" || m.Out != "1.25" {
		t.Fatal(m)
	}
	if !slices.ContainsFunc(v.All, func(m modelChoice) bool {
		return m.ID == "other/id" && m.In == "" && m.Out == "" && m.Capabilities == (pickerCapabilities{})
	}) {
		t.Fatal(v)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"tools":true`, `"imageInput":true`, `"structuredOutput":true`, `"reasoning":true`, `"favorites":[]`, `"in":"0"`, `"inRange":"0–0.000001"`} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("missing %s in %s", field, raw)
		}
	}
	if err := a.chat.SetModelPrice(priceKey(pickerID, domain.GatewayRoute), "3", "4"); err != nil {
		t.Fatal(err)
	}
	if got := pickerView(t, a).Recent[0]; got.Tiered || !got.Own || got.In != "3" || got.InRange != "" {
		t.Fatal(got)
	}
	if base, spread := pickerRates([]domain.TokenTier{{Max: 10, Pico: 3_000_000}, {Min: 10, Pico: 1_000_000}}, ""); base != "3" || spread != "1–3" {
		t.Fatal(base, spread)
	}
}

func TestPickerRedactionAndFailures(t *testing.T) {
	if got := chatConnection("https://host.example/private/key"); got != "https://host.example" {
		t.Fatal(got)
	}
	if got := chatConnection("https://user:pass@host.example:8443/private/key?token=secret#fragment"); got != "https://host.example:8443" {
		t.Fatal(got)
	}
	a, tokens := pickerFixture(t)
	v := pickerView(t, a)
	if err := a.SetChatFavorite(v.Scope, pickerID, true); err != nil {
		t.Fatal(err)
	}
	tokens.fail = errors.New("test keychain")
	if err := a.SetChatSettings(a.chat.config(), "replacement"); err == nil {
		t.Fatal("ignored keychain failure")
	}
	tokens.fail = nil
	tokens.delErr = errors.New("test deletion")
	if err := a.DisconnectChatKey(a.chat.config().URL, v.Current); err == nil {
		t.Fatal("ignored deletion failure")
	}
	tokens.delErr = nil
	f := a.chat.settings
	path := f.path
	f.path = filepath.Join(t.TempDir(), "missing", "config.json")
	bad := pickerView(t, a)
	if a.SetChatFavorite(bad.Scope, "other/id", true) == nil || a.ChooseChatModel(bad.Scope, pickerID) == nil ||
		a.SetChatSettings(a.chat.config(), "replacement") == nil || tokens.m[chatKeyAccount] != "" {
		t.Fatal("failed write changed credentials or returned success")
	}
	f.path = path
	check := func() {
		t.Helper()
		got := pickerView(t, a)
		if got.Scope != v.Scope || got.Current != v.Current || !slices.Equal(got.Favorites, []string{pickerID}) {
			t.Fatal(got)
		}
	}
	check()
	cfg, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg
	check()
}

func TestPickerLateCatalogResponse(t *testing.T) {
	a, _ := pickerFixture(t)
	v := pickerView(t, a)
	loading, resume := make(chan struct{}), make(chan struct{})
	a.chat.prices = func(context.Context) (domain.ModelCatalog, error) {
		close(loading)
		<-resume
		return domain.ModelCatalog{}, nil
	}
	result := make(chan error, 1)
	go func() {
		_, err := a.ChatModels()
		result <- err
	}()
	<-loading
	err := a.SetChatSettings(a.chat.config(), "replacement")
	close(resume)
	if got := <-result; err != nil || !errors.Is(got, errPickerChanged) {
		t.Fatal(err, got)
	}
	if a.SetChatFavorite(v.Scope, pickerID, true) == nil || a.ChooseChatModel(v.Scope, pickerID) == nil {
		t.Fatal("late grant")
	}
}

func TestPickerConcurrentEdits(t *testing.T) {
	a, _ := pickerFixture(t)
	v := pickerView(t, a)
	var wg sync.WaitGroup
	for _, edit := range []func() error{
		func() error { return a.SetChatFavorite(v.Scope, pickerID, true) },
		func() error { return a.SetChatFavorite(v.Scope, "other/id", true) },
		func() error { return a.ChooseChatModel(v.Scope, pickerID) },
		func() error { return a.chat.SetPhoneModel("phone", true) },
		func() error { return a.chat.SetSecondModel("second") },
	} {
		wg.Go(func() {
			if err := edit(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	cfg, err := desktopconfig.Read(a.chat.settings.path)
	if err != nil || cfg.Chat.Model != pickerID || !slices.Equal(cfg.Chat.PhoneModels, []string{"phone"}) || cfg.Chat.SecondModel != "second" ||
		!slices.Equal(slices.Sorted(slices.Values(cfg.ChatPicker.Favorites[pickerEndpoint(a.chat.settings.path, cfg.Chat.URL)])), []string{pickerID, "other/id"}) {
		t.Fatal(cfg.Chat, cfg.ChatPicker, err)
	}
}
