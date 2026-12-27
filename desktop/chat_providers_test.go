package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

const providerTestModel = "anthropic/test-model"

func routedDesk(t *testing.T) (*App, *fakeTokens) {
	t.Helper()
	d, _, tokens, _ := newTestChatDesk(t)
	d.prices = nil
	d.gatewayEndpoints = func(_ context.Context, model string) ([]modelprices.ProviderEndpoint, error) {
		if model != providerTestModel {
			return nil, nil
		}
		return []modelprices.ProviderEndpoint{
			{Provider: "anthropic", In: "3", Out: "15", CacheRead: "0", Availability: "available"},
			{Provider: "vertex", In: "2.5", Out: "12", Availability: "available"},
			{Provider: "bedrock", Availability: "unavailable"},
		}, nil
	}
	return &App{chat: d}, tokens
}

func setRouteSettings(t *testing.T, a *App, address, key string) {
	t.Helper()
	c := desktopconfig.Chat{URL: address, Model: providerTestModel, Mode: desktopconfig.ChatModeContext}
	if err := a.SetChatSettings(c, key); err != nil {
		t.Fatal(err)
	}
}

func routeView(t *testing.T, a *App) chatProviderRoutingView {
	t.Helper()
	v, err := a.ChatProviderRouting()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestChatProviderRuleIsScopedAndPersistent(t *testing.T) {
	a, tokens := routedDesk(t)
	setRouteSettings(t, a, pricesURL, "fixture-first")
	v := routeView(t, a)
	if !v.Supported || v.Mode != "" || len(v.Providers) != 3 ||
		v.Providers[0].CacheRead != "0" || v.Providers[1].CacheRead != "" {
		t.Fatal(v)
	}
	if _, err := a.SetChatProviderRouting(v.Scope, v.Model, "strict", "bedrock"); !errors.Is(err, errProviderSelection) {
		t.Fatalf("unavailable provider was accepted: %v", err)
	}
	if _, err := a.SetChatProviderRouting(v.Scope, v.Model, "strict", "anthropic"); err != nil {
		t.Fatal(err)
	}
	d := a.chat
	cfg, err := desktopconfig.Read(d.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened := newChatDesk(&folderSettings{cfg: cfg, path: d.settings.path, tokens: tokens}, d.dir)
	reopened.gatewayEndpoints = d.gatewayEndpoints
	a = &App{chat: reopened}
	if recovered := routeView(t, a); recovered.Mode != "strict" || recovered.Provider != "anthropic" {
		t.Fatal(recovered)
	}
	if err := a.SetChatModel("vendor/other"); err != nil {
		t.Fatal(err)
	}
	if other := routeView(t, a); other.Mode != "" || other.Provider != "" {
		t.Fatal(other)
	}
	setRouteSettings(t, a, "http://127.0.0.1:11434/v1", "")
	if local := routeView(t, a); local.Supported || local.Provider != "" || len(local.Providers) != 0 {
		t.Fatal(local)
	}
	if _, err := a.SetChatProviderRouting(v.Scope, v.Model, "prefer", "vertex"); !errors.Is(err, errPickerChanged) {
		t.Fatalf("operation from previous address was accepted: %v", err)
	}
	setRouteSettings(t, a, pricesURL, "")
	v = routeView(t, a)
	if v.Provider != "anthropic" {
		t.Fatal(v)
	}
	setRouteSettings(t, a, pricesURL, "fixture-second")
	if switched := routeView(t, a); switched.Provider != "" || switched.Mode != "" || switched.Scope == v.Scope {
		t.Fatal(switched)
	}
	if _, err := a.SetChatProviderRouting(v.Scope, v.Model, "strict", "anthropic"); !errors.Is(err, errPickerChanged) {
		t.Fatalf("operation from previous key was accepted: %v", err)
	}
}

func TestChatProviderLateWriteCannotUndoReset(t *testing.T) {
	a, _ := routedDesk(t)
	setRouteSettings(t, a, pricesURL, "fixture-key")
	v := routeView(t, a)
	scope, err := a.SetChatProviderRouting(v.Scope, v.Model, "strict", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	list := a.chat.gatewayEndpoints
	blocked, release := make(chan struct{}), make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	a.chat.gatewayEndpoints = func(ctx context.Context, model string) ([]modelprices.ProviderEndpoint, error) {
		close(blocked)
		select {
		case <-release:
			return list(ctx, model)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	finished := make(chan error, 1)
	go func() {
		_, late := a.SetChatProviderRouting(scope, v.Model, "prefer", "vertex")
		finished <- late
	}()
	select {
	case <-blocked:
	case early := <-finished:
		t.Fatalf("catalog did not wait: %v", early)
	}
	reset, err := a.SetChatProviderRouting(scope, v.Model, "", "")
	if err != nil || reset == scope {
		t.Fatalf("reset: %q, %v", reset, err)
	}
	close(release)
	released = true
	if err := <-finished; !errors.Is(err, errPickerChanged) {
		t.Fatalf("stale write result: %v", err)
	}
	a.chat.gatewayEndpoints = list
	got := routeView(t, a)
	if got.Mode != "" || got.Provider != "" || got.Scope != reset {
		t.Fatal(got)
	}
}

func TestChatProviderUnavailableDoesNotRetryAndJournalKeepsBothProviders(t *testing.T) {
	a, _ := routedDesk(t)
	setRouteSettings(t, a, pricesURL, "fixture-key")
	d := a.chat
	var requests []string
	d.model = func(c desktopconfig.Chat, key string) chat.Model {
		return llm.Client{BaseURL: c.URL, Model: c.Model, Key: key, HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			defer func() { _ = r.Body.Close() }()
			var body struct {
				ProviderOptions struct {
					Gateway struct {
						Order []string `json:"order"`
						Only  []string `json:"only"`
					} `json:"gateway"`
				} `json:"providerOptions"`
			}
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				return nil, err
			}
			w := httptest.NewRecorder()
			switch g := body.ProviderOptions.Gateway; {
			case slices.Equal(g.Only, []string{"anthropic"}) && len(g.Order) == 0:
				requests = append(requests, "strict")
				w.WriteHeader(http.StatusServiceUnavailable)
			case slices.Equal(g.Order, []string{"anthropic"}) && len(g.Only) == 0:
				requests = append(requests, "prefer")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Ответ [1]"}}],"provider":"vertex"}`)
			default:
				requests = append(requests, "automatic")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Ответ [1]"}}]}`)
			}
			return w.Result(), nil
		})}}
	}
	v := routeView(t, a)
	scope, err := a.SetChatProviderRouting(v.Scope, v.Model, "strict", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Ask(askReq{Question: "Срок поставки?"}); err == nil || !strings.Contains(err.Error(), "по выбранному маршруту") || !slices.Equal(requests, []string{"strict"}) {
		t.Fatal(err, requests)
	}
	scope, err = a.SetChatProviderRouting(scope, v.Model, "prefer", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Ask(askReq{Question: "Срок поставки?"}); err != nil {
		t.Fatal(err)
	}
	// The catalog can be down when the user explicitly returns to automatic routing.
	d.gatewayEndpoints = func(context.Context, string) ([]modelprices.ProviderEndpoint, error) {
		return nil, errors.New("fixture catalog outage")
	}
	if _, err := a.SetChatProviderRouting(scope, v.Model, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Ask(askReq{Question: "Срок поставки?"}); err != nil ||
		!slices.Equal(requests, []string{"strict", "prefer", "automatic"}) {
		t.Fatal(err, requests)
	}
	money, err := a.StatsMoney()
	if err != nil || len(money.Journal) != 3 {
		t.Fatal(money.Journal, err)
	}
	if !slices.ContainsFunc(money.Journal, func(c statsCall) bool {
		return c.Failed && c.RequestedProvider == "anthropic" && c.Provider == ""
	}) || !slices.ContainsFunc(money.Journal, func(c statsCall) bool {
		return !c.Failed && c.RequestedProvider == "anthropic" && c.Provider == "vertex"
	}) {
		t.Fatal(money.Journal)
	}
}
