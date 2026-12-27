package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

func TestChatReasoningPerEndpointAndModel(t *testing.T) {
	d, _, keychain, _ := newTestChatDesk(t)
	a := &App{chat: d}
	const first, second = "vendor/first", "vendor/second"
	d.prices = testReasoningCatalog(map[string][]string{first: {"low", "high"}, second: {"medium"}})
	d.openRouterModels = testReasoningCatalog(map[string][]string{first: {"low", "xhigh"}})

	for _, tc := range []struct{ endpoint, model, effort string }{
		{pricesURL, first, "high"}, {pricesURL, second, "medium"}, {openRouterURL, first, "low"},
	} {
		if err := a.SetChatSettings(desktopconfig.Chat{URL: tc.endpoint, Model: tc.model}, ""); err != nil {
			t.Fatal(err)
		}
		v, err := a.ChatReasoning()
		if err != nil || v.Model != tc.model || v.Effort != "" || !slices.Contains(v.Options, tc.effort) {
			t.Fatal(v, err)
		}
		if err := a.SetChatReasoning(v.Scope, tc.model, "invented"); !errors.Is(err, errReasoningUnconfirmed) {
			t.Fatal(err)
		}
		if err := a.SetChatReasoning(v.Scope, tc.model, tc.effort); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := desktopconfig.Read(d.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened := newChatDesk(&folderSettings{path: d.settings.path, cfg: cfg, tokens: keychain}, d.dir)
	reopened.prices, reopened.openRouterModels = d.prices, d.openRouterModels
	a = &App{chat: reopened}
	for _, tc := range []struct{ endpoint, model, effort string }{
		{openRouterURL, first, "low"}, {pricesURL, second, "medium"}, {pricesURL, first, "high"},
	} {
		if err := a.SetChatSettings(desktopconfig.Chat{URL: tc.endpoint, Model: tc.model}, ""); err != nil {
			t.Fatal(err)
		}
		v, err := a.ChatReasoning()
		if err != nil || v.Effort != tc.effort {
			t.Fatal(v, err)
		}
	}
	stale, _ := a.ChatReasoning()
	if err := a.SetChatSettings(desktopconfig.Chat{URL: openRouterURL, Model: first}, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.SetChatReasoning(stale.Scope, stale.Model, ""); !errors.Is(err, errPickerChanged) {
		t.Fatal(err)
	}
}

func TestChatReasoningAppliesOnlyToChatAnswer(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	d.calls = nil
	a := &App{chat: d}
	settings := desktopconfig.Chat{URL: pricesURL, Model: "vendor/model", Mode: desktopconfig.ChatModeContext}
	d.prices = testReasoningCatalog(map[string][]string{settings.Model: {"high"}})
	var sent []string
	d.model = func(c desktopconfig.Chat, key string) chat.Model {
		return llm.Client{BaseURL: c.URL, Model: c.Model, Key: key, HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			var req struct {
				Reasoning struct {
					Effort string `json:"effort"`
				} `json:"reasoning"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			sent = append(sent, req.Reasoning.Effort)
			reply := `{"choices":[{"message":{"content":"Ответ [1]"}}],"usage":{"prompt_tokens":12,"completion_tokens":5,"completion_tokens_details":{"reasoning_tokens":0}}}`
			w := httptest.NewRecorder()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, reply)
			return w.Result(), nil
		})}}
	}
	if err := a.SetChatSettings(settings, "test-chat"); err != nil {
		t.Fatal(err)
	}
	v, err := a.ChatReasoning()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetChatReasoning(v.Scope, v.Model, "high"); err != nil {
		t.Fatal(err)
	}
	c, err := d.Ask(askReq{Question: "какой срок"})
	if err != nil {
		t.Fatal(err)
	}
	m := c.Messages[1]
	if m.ReasoningEffort != "high" || m.ReasoningTokens == nil || *m.ReasoningTokens != 0 {
		t.Fatal(m)
	}
	if _, err := d.modelText("system", "market"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{"high", ""}) {
		t.Fatal(sent)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{}, errors.New("test catalog outage")
	}
	if _, err := d.Ask(askReq{Question: "repeat"}); !errors.Is(err, errReasoningUnconfirmed) || len(sent) != 2 {
		t.Fatal(err, sent)
	}
	if err := a.SetChatReasoning(v.Scope, v.Model, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ask(askReq{Question: "repeat"}); err != nil || !slices.Equal(sent, []string{"high", "", ""}) {
		t.Fatal(err, strings.Join(sent, ","))
	}
}

func testReasoningCatalog(levels map[string][]string) priceList {
	return func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{ReasoningEfforts: levels}, nil
	}
}
