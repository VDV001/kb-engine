package main

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

const quoteTestModel = "anthropic/example"

func costFixture(t *testing.T) *App {
	t.Helper()
	d, _, _, _ := newTestChatDesk(t)
	p, err := domain.ParseModelPricePerMillion("0.07", "0.35")
	if err != nil {
		t.Fatal(err)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		t.Fatal("оценка запросила каталог в сети")
		return domain.ModelCatalog{}, nil
	}
	d.costRates = func() (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Prices: map[string]domain.ModelPrice{quoteTestModel: p}}, nil
	}
	cfg := desktopconfig.Chat{URL: pricesURL, Model: quoteTestModel, Mode: desktopconfig.ChatModeContext, MaxOutputTokens: 128}
	if err := d.SetSettings(cfg, "fixture-key"); err != nil {
		t.Fatal(err)
	}
	return &App{chat: d}
}

func TestChatCostEstimateReadsOnlyLocalScenario(t *testing.T) {
	a := costFixture(t)
	a.chat.search = func(context.Context, string, int) ([]chat.Doc, error) {
		t.Fatal("оценка запустила поиск")
		return nil, nil
	}
	a.chat.attach = func(context.Context, string) (chat.Doc, error) {
		t.Fatal("оценка прочитала вложение")
		return chat.Doc{}, nil
	}
	a.chat.model = func(desktopconfig.Chat, string) chat.Model {
		t.Fatal("оценка обратилась к модели")
		return nil
	}
	r := askReq{Question: "Найди ответ", Refs: []string{"url:https://example.invalid/private"}}
	v, err := a.ChatCostEstimate(r)
	if err != nil || v.Currency != "USD" || v.InputPico == "" || v.OutputTokens != nil || v.QuotePico != "" ||
		v.AtLimitPico == "" || v.MaxOutputTokens != 128 || !strings.Contains(strings.Join(v.Limitations, " "), "Вложения · 1") {
		t.Fatal(v, err)
	}
	r.Question += strings.Repeat(" еще текст", 40)
	next, err := a.ChatCostEstimate(r)
	if err != nil || next.InputTokens <= v.InputTokens || next.InputPico == v.InputPico {
		t.Fatal(next, err)
	}
	calls, _, err := a.chat.calls.Load()
	if err != nil || len(calls) != 0 {
		t.Fatal(calls, err)
	}
}

func TestChatCostStrictProviderUsesOnlyLocalProviderRate(t *testing.T) {
	a := costFixture(t)
	requests := 0
	a.chat.gatewayEndpoints = func(context.Context, string) ([]modelprices.ProviderEndpoint, error) {
		requests++
		return []modelprices.ProviderEndpoint{{Provider: "vertex", In: "0", Out: "0", Availability: "available"}}, nil
	}
	opts, err := a.ChatProviderRouting()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetChatProviderRouting(opts.Scope, opts.Model, "strict", "vertex"); err != nil {
		t.Fatal(err)
	}
	q, err := a.ChatCostEstimate(askReq{Question: "оценка"})
	if err != nil || requests != 2 || q.InputPico != "0" || q.AtLimitPico != "0" {
		t.Fatal(q, requests, err)
	}
	a.chat.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	q, err = a.ChatCostEstimate(askReq{Question: "оценка"})
	if err != nil || requests != 2 || q.InputPico != "" || q.TariffSource != "" {
		t.Fatal(q, requests, err)
	}
}

func TestChatCostFactKeepsGatewayZeroAndOneJournalRecord(t *testing.T) {
	a := costFixture(t)
	a.chat.model = func(c desktopconfig.Chat, key string) chat.Model {
		return llm.Client{BaseURL: c.URL, Model: c.Model, Key: key, HTTP: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				defer func() { _ = r.Body.Close() }()
				var req struct {
					Limit int `json:"max_tokens"`
				}
				if err := json.UnmarshalRead(r.Body, &req); err != nil || req.Limit != 128 {
					t.Fatal(req.Limit, err)
				}
				w := httptest.NewRecorder()
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Ответ [1]"}}],"usage":{"cost":0,"prompt_tokens":17,"completion_tokens":3}}`)
				return w.Result(), nil
			}),
		}}
	}
	rec, err := a.Ask(askReq{Question: "какой срок"})
	if err != nil {
		t.Fatal(err)
	}
	fact := rec.Messages[1].Cost
	if fact == nil || fact.ActualPico != "0" || fact.Calls != 1 || fact.BilledCalls != 1 {
		t.Fatal(fact)
	}
	next, err := a.ChatCostEstimate(askReq{ID: rec.ID, Question: "уточни"})
	if err != nil || next.OutputTokens == nil || *next.OutputTokens != 3 || next.QuotePico == "" {
		t.Fatal(next, err)
	}
	calls, _, err := a.chat.calls.Load()
	if err != nil || len(calls) != 1 || !calls[0].Billed() || calls[0].Cost() != 0 {
		t.Fatal(calls, err)
	}
}

func TestChatCostAfterTariffChangeKeepsShownEstimate(t *testing.T) {
	a := costFixture(t)
	r := askReq{Question: "сколько будет стоить"}
	shown, err := a.ChatCostEstimate(r)
	if err != nil || shown.QuoteID == "" || shown.InputPico == "" {
		t.Fatal(shown, err)
	}
	if err := a.SetModelPrice(priceKey(quoteTestModel, domain.GatewayRoute), "0", "0"); err != nil {
		t.Fatal(err)
	}
	fresh, err := a.ChatCostEstimate(r)
	if err != nil || fresh.InputPico != "0" {
		t.Fatal(fresh, err)
	}
	r.QuoteID = shown.QuoteID
	result, err := a.Ask(r)
	if err != nil {
		t.Fatal(err)
	}
	fact := result.Messages[1].Cost
	if fact == nil || !fact.Shown || !fact.Changed || fact.Estimate.InputPico != shown.InputPico || fact.Estimate.QuoteID != "" {
		t.Fatal(fact)
	}
	r.Question = "другой вопрос"
	freshTurn, err := a.Ask(r)
	if err != nil {
		t.Fatal(err)
	}
	fact = freshTurn.Messages[1].Cost
	if fact == nil || fact.Shown || fact.Estimate.InputPico != "0" {
		t.Fatal(fact)
	}
}

type costScript struct {
	replies []chat.ModelReply
}

func (m *costScript) Complete(context.Context, []chat.ModelMessage, []chat.Tool) (chat.ModelReply, error) {
	reply := m.replies[0]
	m.replies = m.replies[1:]
	return reply, nil
}

func (m *costScript) Stream(ctx context.Context, messages []chat.ModelMessage, tools []chat.Tool, show func(string)) (chat.ModelReply, error) {
	reply, err := m.Complete(ctx, messages, tools)
	show(reply.Content)
	return reply, err
}

func TestChatCostStreamingToolRoundSumsOnlyProviderCharges(t *testing.T) {
	a := costFixture(t)
	cfg := a.chat.config()
	cfg.Mode = desktopconfig.ChatModeTools
	if err := a.chat.SetSettings(cfg, ""); err != nil {
		t.Fatal(err)
	}
	m := &costScript{replies: []chat.ModelReply{
		{ToolCalls: []chat.ToolCall{{ID: "search", Name: "search", Arguments: `{"query":"договор"}`}},
			Usage: chat.Usage{CostPico: new(int64(700)), Details: domain.CallDetails{Provider: "first"}}},
		{Content: "Ответ", Usage: chat.Usage{In: 40, Out: 12, Counted: true, Details: domain.CallDetails{Provider: "fallback"}}},
	}}
	a.chat.model = func(desktopconfig.Chat, string) chat.Model { return m }
	rec, err := a.chat.ask(t.Context(), askReq{Question: "найди договор"}, askOut{show: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	fact := rec.Messages[1].Cost
	if fact == nil || fact.ActualPico != "700" || fact.Calls != 2 || fact.BilledCalls != 1 ||
		strings.Join(fact.Providers, ",") != "first,fallback" {
		t.Fatal(fact)
	}
	calls, _, err := a.chat.calls.Load()
	if err != nil || len(calls) != 2 || calls[1].Billed() {
		t.Fatal(calls, err)
	}
}
