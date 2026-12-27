package main

import (
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

const costEndpointTTL = 15 * time.Minute

type chatCostView struct {
	QuoteID         string   `json:"quoteId,omitempty"`
	ExpiresAt       int64    `json:"expiresAt,omitempty"`
	Currency        string   `json:"currency"`
	Model           string   `json:"model"`
	Route           string   `json:"route"`
	TariffSource    string   `json:"tariffSource,omitempty"`
	InputTokens     int      `json:"inputTokens"`
	OutputTokens    *int     `json:"outputTokens,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens"`
	QuotePico       string   `json:"quotePico,omitempty"`
	InputPico       string   `json:"inputPico,omitempty"`
	OutputPico      string   `json:"outputPico,omitempty"`
	AtLimitPico     string   `json:"atLimitPico,omitempty"`
	Assumption      string   `json:"assumption,omitempty"`
	Components      []string `json:"components"`
	Limitations     []string `json:"limitations"`
	Partial         bool     `json:"partial"`
	basis           string
}

type chatTurnCost struct {
	Estimate     chatCostView `json:"estimate"`
	ActualPico   string       `json:"actualPico,omitempty"`
	Calls        int          `json:"calls"`
	BilledCalls  int          `json:"billedCalls"`
	Note         string       `json:"note"`
	Shown        bool         `json:"shown,omitempty"`
	Changed      bool         `json:"changed,omitempty"`
	Background   bool         `json:"background,omitempty"`
	Providers    []string     `json:"providers,omitempty"`
	Basis        string       `json:"basis,omitempty"`
	OutputTokens *int         `json:"outputTokens,omitempty"`
	FactModel    string       `json:"usedModel,omitempty"`
	factModel    string
	pico         int64
	overflow     bool
}

type chatCostPreview struct {
	quote   chatCostView
	request askReq
	updated time.Time
}

type chatCostPreviews struct {
	mu     sync.Mutex
	serial uint64
	recent [32]chatCostPreview
}

func (p *chatCostPreviews) keep(v chatCostView, r askReq, rec chatRecord) chatCostView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serial++
	v.QuoteID = strconv.FormatUint(p.serial, 10)
	r.Refs, r.Sources = slices.Clone(r.Refs), slices.Clone(r.Sources)
	p.recent[p.serial%uint64(len(p.recent))] = chatCostPreview{quote: v, request: r, updated: rec.Updated}
	return v
}

func (p *chatCostPreviews) forTurn(r askReq, rec chatRecord, fresh chatCostView, background bool) *chatTurnCost {
	f := &chatTurnCost{Estimate: fresh, Basis: fresh.basis, FactModel: fresh.Model, Background: background}
	f.Estimate.ExpiresAt = 0
	id, err := strconv.ParseUint(r.QuoteID, 10, 64)
	if err != nil || id == 0 {
		return f
	}
	p.mu.Lock()
	entry := p.recent[id%uint64(len(p.recent))]
	p.mu.Unlock()
	if entry.quote.QuoteID == r.QuoteID && entry.matches(r) {
		shown := entry.quote
		f.Shown = true
		f.Changed = !entry.updated.Equal(rec.Updated) || !shown.sameBasis(fresh)
		shown.QuoteID, shown.ExpiresAt = "", 0
		f.Estimate = shown
	}
	return f
}

func (e chatCostPreview) matches(r askReq) bool {
	s := e.request
	return s.ID == r.ID && s.Role == r.Role && s.Portrait == r.Portrait &&
		strings.TrimSpace(s.Question) == strings.TrimSpace(r.Question) &&
		slices.Equal(s.Refs, r.Refs) && slices.Equal(s.Sources, r.Sources) && len(r.docs) == 0
}

func (v chatCostView) sameBasis(w chatCostView) bool {
	return v.basis == w.basis && v.ExpiresAt == w.ExpiresAt && v.InputTokens == w.InputTokens &&
		v.MaxOutputTokens == w.MaxOutputTokens && v.TariffSource == w.TariffSource && v.InputPico == w.InputPico &&
		v.QuotePico == w.QuotePico && v.OutputPico == w.OutputPico && v.AtLimitPico == w.AtLimitPico &&
		slices.Equal(v.Limitations, w.Limitations)
}

func (f *chatTurnCost) observe(u chat.Usage) {
	f.Calls++
	f.OutputTokens = nil
	f.factModel = u.Details.ResponseModel
	if provider := u.Details.Provider; provider != "" && !slices.Contains(f.Providers, provider) {
		f.Providers = append(f.Providers, provider)
	}
	if u.Counted {
		f.OutputTokens = new(u.Out)
	}
	if u.CostPico == nil || *u.CostPico < 0 {
		return
	}
	f.BilledCalls++
	if *u.CostPico > math.MaxInt64-f.pico {
		f.overflow = true
		return
	}
	f.pico += *u.CostPico
}

func (f *chatTurnCost) finish() *chatTurnCost {
	if f.Calls == 0 {
		return nil
	}
	if f.factModel != "" && f.factModel != f.FactModel {
		f.OutputTokens = nil
	}
	if f.factModel != "" {
		f.FactModel = f.factModel
	}
	if f.BilledCalls > 0 && !f.overflow {
		f.ActualPico = strconv.FormatInt(f.pico, 10)
	}
	switch {
	case f.overflow:
		f.Note = "Сумму вызовов не удалось представить целиком. Отдельные расходы доступны в журнале."
	case f.BilledCalls == 0:
		f.Note = "Провайдер не сообщил стоимость. Расчет в статистике может быть приблизительным."
	case f.BilledCalls < f.Calls:
		f.Note = "Показана известная часть расходов. По остальным вызовам провайдер не сообщил стоимость."
	default:
		f.Note = "Сумма получена из ответов провайдера. Она может отличаться из-за длины ответа, рассуждения, кеша, маршрута и дополнительных вызовов поиска."
	}
	return f
}

type cachedCostEndpoints struct {
	started time.Time
	at      time.Time
	rows    []modelprices.ProviderEndpoint
}

func (d *chatDesk) rememberCostEndpoints(model string, started time.Time, rows []modelprices.ProviderEndpoint, err error) {
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	if d.costEndpoints[model].started.After(started) {
		return
	}
	if len(d.costEndpoints) >= 64 || d.costEndpoints == nil {
		d.costEndpoints = make(map[string]cachedCostEndpoints)
	}
	entry := cachedCostEndpoints{started: started}
	if err == nil {
		entry.at, entry.rows = d.now(), slices.Clone(rows)
	}
	d.costEndpoints[model] = entry
}

type costQuoteSettings struct {
	spend  desktopconfig.Spend
	rule   desktopconfig.ChatProviderRoute
	effort string
	basis  string
	rows   []modelprices.ProviderEndpoint
	until  time.Time
}

func (d *chatDesk) costSettingsLocked(c desktopconfig.Chat) costQuoteSettings {
	f := d.settings
	endpoint := pickerEndpoint(f.path, c.URL)
	v := costQuoteSettings{spend: f.cfg.Spend, rule: f.providerRuleLocked(c), effort: f.cfg.ChatReasoning[endpoint][c.Model]}
	if rows := d.costEndpoints[c.Model]; d.now().Before(rows.at.Add(costEndpointTTL)) && routingGateway(c.URL) {
		v.rows, v.until = rows.rows, rows.at.Add(costEndpointTTL)
	}
	basis := strings.Join([]string{endpoint, f.cfg.ChatPicker.Revision, c.Model, v.rule.Mode, v.rule.Provider}, "\x00")
	v.basis = fmt.Sprintf("%x", sha256.Sum256([]byte(basis)))
	return v
}

// ChatCostEstimate builds a local quote without resolving links or invoking models.
func (a *App) ChatCostEstimate(r askReq) (chatCostView, error) {
	d := a.chat
	var rec chatRecord
	if r.ID != "" {
		var err error
		rec, err = d.load(r.ID)
		if err != nil {
			return chatCostView{}, err
		}
	}
	f := d.settings
	f.mu.Lock()
	c := roleModel(f.cfg.Chat.WithDefaults(), r.Role)
	settings := d.costSettingsLocked(c)
	f.mu.Unlock()
	estimate := d.quoteWithSettings(c, rec, r, settings.effort, settings)
	return d.costPreviews.keep(estimate, r, rec), nil
}

func initialCostView(c desktopconfig.Chat, rec chatRecord, r askReq, effort string, settings costQuoteSettings) chatCostView {
	h := history(rec)
	mode := chatMode(c)
	v := chatCostView{Currency: "USD", Model: c.Model, MaxOutputTokens: c.MaxOutputTokens,
		Route: chatConnection(c.URL), Components: []string{"Черновик и основная системная инструкция"},
		Limitations: []string{"Точный токенизатор неизвестен. Приближение — 1 токен на 4 символа с запасом на оформление сообщений."},
		basis:       settings.basis + ":" + effort}
	if len(h) > 0 {
		v.Components = append(v.Components, fmt.Sprintf("История · %d сообщений с учетом сжатия", len(h)))
	}
	if n := len(r.Refs) + len(r.docs); n > 0 {
		v.Limitations = append(v.Limitations, fmt.Sprintf("Вложения · %d. Их содержимое считается при отправке.", n))
	}
	v.Limitations = append(v.Limitations, "Подобранные документы, ссылки и портрет человека могут увеличить запрос.")
	if memoryOn(c) && !c.MemoryOff {
		v.Limitations = append(v.Limitations, "Фоновый разбор ответа для портрета учитывается отдельно в статистике.")
	}
	if mode == chat.ModeTools {
		v.Limitations = append(v.Limitations, "Дополнительные вызовы и ответы инструментов оплачиваются отдельно от этой оценки.")
	}
	if effort != "" {
		v.Components = append(v.Components, "Режим рассуждения · "+effort)
		v.Limitations = append(v.Limitations, "Токены рассуждения могут входить в расход на выход.")
	}
	v.InputTokens = approximateRequestTokens(chat.KnownRequestMessages(h, r.Question, mode))
	v.OutputTokens = recentOutput(rec, v.basis, c.MaxOutputTokens)
	if v.OutputTokens != nil {
		v.Assumption = "Выход оценен по последнему сравнимому ответу."
	} else {
		v.Assumption = "Длина ответа неизвестна. Оценка показывает только вход."
	}
	v.Partial = true
	return v
}

func approximateRequestTokens(messages []chat.ModelMessage) int {
	total := 3
	for _, m := range messages {
		total += 4 + (utf8.RuneCountInString(m.Content)+3)/4
	}
	return total
}

func recentOutput(rec chatRecord, basis string, limit int) *int {
	for i := len(rec.Messages) - 1; i >= 0; i-- {
		c := rec.Messages[i].Cost
		if c == nil || c.OutputTokens == nil || c.Basis != basis {
			continue
		}
		out := *c.OutputTokens
		if limit > 0 {
			out = min(out, limit)
		}
		return new(out)
	}
	return nil
}

type localCostRates struct {
	source string
	flat   *domain.ModelPrice
	tariff *domain.ModelTariff
}

func (r localCostRates) quote(in int, out *int) domain.CostQuote {
	if r.tariff != nil {
		return r.tariff.Quote(in, out, new(0), new(0))
	}
	if r.flat != nil {
		return r.flat.Quote(in, out)
	}
	return domain.CostQuote{}
}

func (d *chatDesk) quoteWithSettings(c desktopconfig.Chat, rec chatRecord, req askReq, effort string, s costQuoteSettings) chatCostView {
	v := initialCostView(c, rec, req, effort, s)
	rates := d.localCostRates(c, s)
	v.TariffSource = rates.source
	if s.rule.Mode == "strict" && rates.source == "Сохраненная цена поставщика" {
		v.ExpiresAt = s.until.UnixMilli()
	}
	if s.rule.Provider != "" {
		v.Route += " · " + s.rule.Provider
	}
	if isGateway(c.URL) && s.rule.Mode != "strict" {
		v.Limitations = append(v.Limitations, "Шлюз может выбрать другого поставщика. Конечная ставка уточняется после ответа.")
	}
	if rates.source == "" {
		v.Limitations = append(v.Limitations, "Цена для выбранного маршрута неизвестна.")
		return v
	}
	v.Limitations = append(v.Limitations, "Сценарий без кеша. Сумма не является гарантированным пределом.")
	q := rates.quote(v.InputTokens, v.OutputTokens)
	v.QuotePico, v.InputPico, v.OutputPico = quotePico(q.Total), quotePico(q.Input), quotePico(q.Output)
	if q.Input == nil {
		v.Limitations = append(v.Limitations, "Сумма за вход неизвестна для этого сценария.")
	}
	if v.OutputTokens != nil && q.Output == nil {
		v.Limitations = append(v.Limitations, "Сумма за ответ неизвестна для этого сценария.")
	}
	if v.MaxOutputTokens > 0 {
		v.AtLimitPico = quotePico(rates.quote(v.InputTokens, new(v.MaxOutputTokens)).Total)
	}
	return v
}

func quotePico(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}

func (d *chatDesk) localCostRates(c desktopconfig.Chat, s costQuoteSettings) localCostRates {
	route := modelRoute(c.URL)
	var catalog domain.ModelCatalog
	if route == domain.GatewayRoute && d.costRates != nil {
		catalog, _ = d.costRates()
	}
	book := spendModelBook(catalog, s.spend)
	p, source, known := book.rate(c.Model, route)
	if known && source == "своя" {
		return localCostRates{source: "Своя цена из статистики", flat: &p}
	}
	if route == domain.GatewayRoute && s.rule.Mode == "strict" {
		return selectedEndpointRates(s.rows, s.rule.Provider)
	}
	if tariff, ok := catalog.Tariffs[c.Model]; ok {
		return localCostRates{source: "Сохраненный тариф шлюза", tariff: &tariff}
	}
	if known {
		return localCostRates{source: "Сохраненный тариф шлюза", flat: &p}
	}
	return localCostRates{}
}

func selectedEndpointRates(rows []modelprices.ProviderEndpoint, provider string) localCostRates {
	for _, row := range rows {
		if row.Provider != provider || row.Availability != "available" {
			continue
		}
		t := domain.ModelTariff{Input: flatCostTier(row.In), Output: flatCostTier(row.Out)}
		if len(t.Input) > 0 || len(t.Output) > 0 {
			return localCostRates{source: "Сохраненная цена поставщика", tariff: &t}
		}
	}
	return localCostRates{}
}

func flatCostTier(price string) []domain.TokenTier {
	p, err := domain.ParseModelPricePerMillion(price, "0")
	if err != nil {
		return nil
	}
	pico, ok := p.CheckedCost(1, 0)
	if !ok {
		return nil
	}
	return []domain.TokenTier{{Pico: pico}}
}
