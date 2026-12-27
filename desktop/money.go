package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/big"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

// pricesURL — список моделей шлюза, откуда «Деньги» берут цены (решение
// владельца 07.11: цены шлюза, своя правка в настройках).
const pricesURL = "https://ai-gateway.vercel.sh/v1"

// pricesTimeout — сколько ждать шлюз: «Деньги» не висят на сети.
const pricesTimeout = 10 * time.Second

// priceList gives model prices by id; ошибка — почему цены не свежие (могут быть и вчерашние).
type priceList func(context.Context) (domain.ModelCatalog, error)

func gatewayPriceCache(dir string) *modelprices.Cache {
	return &modelprices.Cache{Path: filepath.Join(filepath.Dir(dir), "prices.json"), BaseURL: pricesURL, Now: time.Now}
}

// ownFirst is the price book: своя цена главнее шлюза.
type ownFirst struct {
	own          map[string]domain.ModelPrice
	gateway      domain.ModelCatalog
	index        domain.ModelIndex
	gatewayAlias map[string]string
	catalogOnly  map[string]bool
	unscoped     map[string]bool
}

func (b ownFirst) ReportingModel(c domain.ModelCall) string {
	id := c.Model()
	if c.Route() == domain.GatewayRoute {
		// The returned model is the rate editor's identity after a gateway fallback.
		if returned := c.Details().ResponseModel; returned != "" {
			id = returned
		}
		id, _ = b.index.Resolve(id)
	}
	return id
}

func (b ownFirst) Estimate(c domain.ModelCall) usage.CallCost {
	if c.Purpose() == domain.CallBenchmark {
		return usage.CallCost{Source: usage.CostUnknown}
	}
	id := b.ReportingModel(c)
	details := c.Details()
	p, source, known := b.rate(id, c.Route())
	if source == "своя" {
		if pico, ok := p.CheckedCost(c.In(), c.Out()); ok {
			return usage.CallCost{Pico: pico, Source: usage.CostOwn}
		}
		return usage.CallCost{Source: usage.CostUnknown}
	}
	if tariff, hasTariff := b.gateway.Tariffs[id]; hasTariff && c.Route() == domain.GatewayRoute {
		if pico, ok := tariff.Estimate(c); ok {
			return usage.CallCost{Pico: pico, Source: usage.CostCatalog}
		}
		return usage.CallCost{Source: usage.CostUnknown}
	}
	// A legacy flat catalog has no cache rates. A call that used the cache
	// needs a richer tariff or an explicit user rate.
	if c.Route() == domain.GatewayRoute && (details.CacheRead != nil && *details.CacheRead > 0 || details.CacheWrite != nil && *details.CacheWrite > 0) {
		return usage.CallCost{Source: usage.CostUnknown}
	}
	if known {
		if pico, ok := p.CheckedCost(c.In(), c.Out()); ok {
			return usage.CallCost{Pico: pico, Source: usage.CostCatalog}
		}
	}
	return usage.CallCost{Source: usage.CostUnknown}
}

// ponytail: the journal distinguishes custom from gateway, but cannot
// split two custom servers until it records a stable provider ID.
func priceKey(id string, route domain.ModelRoute) string {
	if route != domain.GatewayRoute && route != domain.CustomRoute {
		return "@unknown:" + id
	}
	return "@" + string(route) + ":" + id
}

func isScopedPriceKey(key string) bool {
	prefix, _, found := strings.Cut(key, ":")
	return found && (prefix == "@gateway" || prefix == "@custom" || prefix == "@unknown")
}

func (b ownFirst) rateKey(id string, route domain.ModelRoute) string {
	key := priceKey(id, route)
	if route == domain.GatewayRoute && !b.catalogOnly[key] {
		if _, exact := b.own[key]; !exact && b.gatewayAlias[id] != "" {
			return b.gatewayAlias[id]
		}
	}
	return key
}

func (b ownFirst) rate(id string, route domain.ModelRoute) (domain.ModelPrice, string, bool) {
	// A short gateway label may stand for several models. Use an explicit
	// price only after the catalog confirms that it is a request ID.
	if route == domain.GatewayRoute && !strings.Contains(id, "/") {
		if resolved, known := b.index.Resolve(id); !known || resolved != id {
			return domain.ModelPrice{}, "", false
		}
	}
	if p, ok := b.own[b.rateKey(id, route)]; ok {
		return p, "своя", true
	}
	// Old keys carry no route. Keep them for old calls and let the user
	// explicitly set the rate for a known route.
	if route != domain.GatewayRoute && route != domain.CustomRoute && !isScopedPriceKey(id) {
		if p, ok := b.own[id]; ok {
			return p, "своя", true
		}
	}
	if route == domain.GatewayRoute {
		if p, ok := b.gateway.Prices[id]; ok {
			return p, "шлюз", true
		}
	}
	return domain.ModelPrice{}, "", false
}

// modelBook shares a single catalog snapshot between the picker and reporting.
func (d *chatDesk) modelBook(chatURL string, spend desktopconfig.Spend, history bool) (ownFirst, string) {
	var gw domain.ModelCatalog
	var err error
	activeGateway := isGateway(chatURL)
	switch {
	case activeGateway && d.prices != nil:
		ctx, cancel := context.WithTimeout(context.Background(), pricesTimeout)
		defer cancel()
		gw, err = d.prices(ctx)
	case !activeGateway && history:
		gw, err = gatewayPriceCache(d.dir).CachedCatalog()
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	book := spendModelBook(gw, spend)
	if err != nil {
		return book, err.Error()
	}
	return book, ""
}

func spendModelBook(gw domain.ModelCatalog, spend desktopconfig.Spend) ownFirst {
	own := make(map[string]domain.ModelPrice, len(spend.Prices))
	catalogOnly := map[string]bool{}
	for m, p := range spend.Prices {
		if p.UseCatalog {
			catalogOnly[m] = true
			continue
		}
		if mp, err := domain.ParseModelPricePerMillion(p.In, p.Out); err == nil {
			own[m] = mp
		}
	}
	book := newModelBook(gw, own)
	book.catalogOnly = catalogOnly
	return book
}

func newModelBook(gw domain.ModelCatalog, own map[string]domain.ModelPrice) ownFirst {
	index := gw.Index()
	aliases := map[string]string{}
	unscoped := map[string]bool{}
	for key := range own {
		if raw, ok := strings.CutPrefix(key, "@gateway:"); ok {
			if id, known := index.Resolve(raw); known && id != raw {
				if _, exists := aliases[id]; exists {
					aliases[id] = ""
				} else {
					aliases[id] = key
				}
			}
		} else if !isScopedPriceKey(key) {
			id, _ := index.Resolve(key)
			unscoped[id] = true
		}
	}
	return ownFirst{own: own, gateway: gw, index: index, gatewayAlias: aliases, unscoped: unscoped}
}

const unscopedPriceNote = "У прежней цены не указан маршрут. Чтобы назначить цену для шлюза или своего сервера, сохраните её в соответствующей строке раздела «Деньги»."
const missingRoutePriceNote = "Для старых вызовов без маршрута цена каталога не применяется. При необходимости задайте цену в строке «маршрут неизвестен»."

type spendBreakdownView struct {
	ActualPico     string `json:"actualPico"`
	EstimatedPico  string `json:"estimatedPico"`
	ActualCalls    int    `json:"actualCalls"`
	EstimatedCalls int    `json:"estimatedCalls"`
	UnknownCalls   int    `json:"unknownCalls"`
}

func spendView(s usage.SpendBreakdown) spendBreakdownView {
	actual, estimated := s.PicoStrings()
	return spendBreakdownView{actual, estimated, s.ActualCalls, s.EstimatedCalls, s.UnknownCalls}
}

type moneyGroup struct {
	ID    string             `json:"id"`
	Title string             `json:"title"`
	Cost  float64            `json:"cost"` // долларов
	Calls int                `json:"calls"`
	Spend spendBreakdownView `json:"spend"`
}

// moneyChat is one chat in the month's spend (#541): Share — доля общего
// расхода месяца (0..1).
type moneyChat struct {
	ID    string             `json:"id"`
	Title string             `json:"title"`
	Cost  float64            `json:"cost"`
	Calls int                `json:"calls"`
	Share float64            `json:"share"`
	Spend spendBreakdownView `json:"spend"`
}

type moneyModel struct {
	Route      domain.ModelRoute `json:"route"`
	PriceKey   string            `json:"priceKey,omitempty"`
	PriceScope string            `json:"priceScope,omitempty"`
	LogIDs     []string          `json:"logIDs"`
	ID         string            `json:"id"`
	Cost       float64           `json:"cost"`
	Calls      int               `json:"calls"`
	Priced     bool              `json:"priced"`
	// Priceable — у модели есть вызовы со счетом токенов; облачной речи (без
	// счета или с ценой от шлюза) своя цена ничего бы не поменяла — окно не
	// дает ее вводить.
	Priceable      bool               `json:"priceable"`
	Source         string             `json:"source"` // «своя», «шлюз» или пусто — цены нет
	In             string             `json:"in"`     // долларов за 1 млн токенов
	Out            string             `json:"out"`
	Spend          spendBreakdownView `json:"spend"`
	CatalogPricing string             `json:"catalogPricing,omitempty"`
}

// moneyView is the month's spend for the page; доллары — только для показа,
// считается все в пикодолларах.
type moneyView struct {
	Month        string               `json:"month"`
	DaysPassed   int                  `json:"daysPassed"`
	DaysInMonth  int                  `json:"daysInMonth"`
	Spent        float64              `json:"spent"`
	Forecast     float64              `json:"forecast"`
	ForecastPico string               `json:"forecastPico"`
	Days         []float64            `json:"days"`
	Purposes     []moneyGroup         `json:"purposes"`
	Models       []moneyModel         `json:"models"`
	Chats        []moneyChat          `json:"chats"`
	Uncounted    int                  `json:"uncounted"`
	Unpriced     int                  `json:"unpriced"`
	Limit        string               `json:"limit"`
	PriceNote    string               `json:"priceNote"` // почему цены шлюза не свежие
	Spend        spendBreakdownView   `json:"spend"`
	DaySpend     []spendBreakdownView `json:"daySpend"`
	Journal      []statsCall          `json:"journal"`
}

const picoPerDollar = 1e12

func dollars(pico int64) float64 { return float64(pico) / picoPerDollar }

func exactDollars(pico *big.Int) float64 {
	v, _ := pico.Float64()
	return v / picoPerDollar
}

func (d *chatDesk) spendConfig() (desktopconfig.Spend, string) {
	d.settings.mu.Lock()
	defer d.settings.mu.Unlock()
	return d.settings.cfg.Spend, d.settings.cfg.Chat.WithDefaults().URL
}

// StatsMoney returns the spend of the current month.
func (d *chatDesk) StatsMoney() (moneyView, error) {
	if d.calls == nil {
		return moneyView{}, errors.New("журнал вызовов модели не ведется")
	}
	calls, _, err := d.accountedCalls()
	if err != nil {
		return moneyView{}, err
	}
	spend, chatURL := d.spendConfig()
	v := moneyView{Limit: spend.Limit, Purposes: []moneyGroup{}, Models: []moneyModel{}, Chats: []moneyChat{}}
	history := slices.ContainsFunc(calls, func(c domain.ModelCall) bool {
		return c.Route() == domain.GatewayRoute
	})
	book, note := d.modelBook(chatURL, spend, history)
	v.PriceNote = note
	now := d.now()
	m := usage.NewMoney(calls, now, book)
	v.Journal = make([]statsCall, 0, len(m.Journal))
	for _, c := range m.Journal {
		v.Journal = append(v.Journal, statsCallView(c, now.Location()))
	}
	v.Month, v.DaysPassed, v.DaysInMonth = m.Month, m.DaysPassed, m.DaysInMonth
	forecast := m.ForecastPico()
	v.Spent, v.Forecast, v.Uncounted, v.Unpriced = exactDollars(m.Spend.TotalPico()), exactDollars(forecast), m.Uncounted, m.Unpriced
	v.ForecastPico = forecast.String()
	v.Spend = spendView(m.Spend)
	for _, s := range m.DaySpend {
		v.Days = append(v.Days, exactDollars(s.TotalPico()))
		v.DaySpend = append(v.DaySpend, spendView(s))
	}
	for _, p := range m.Purposes {
		v.Purposes = append(v.Purposes, moneyGroup{ID: string(p.Purpose), Title: purposeTitles[p.Purpose], Cost: exactDollars(p.Spend.TotalPico()), Calls: p.Calls, Spend: spendView(p.Spend)})
	}
	v.Chats = d.chatsView(m)
	for _, x := range m.Models {
		mm := moneyModel{ID: x.Model, Route: x.Route, LogIDs: x.LogIDs, Cost: exactDollars(x.Spend.TotalPico()), Calls: x.Calls, Priced: x.Priced, Priceable: x.Counted > 0, Spend: spendView(x.Spend)}
		switch x.Route {
		case domain.GatewayRoute:
			mm.PriceScope = "шлюз"
		case domain.CustomRoute:
			mm.PriceScope = "свой сервер"
		default:
			mm.PriceScope = "маршрут неизвестен"
		}
		if mm.Priceable {
			mm.PriceKey = priceKey(x.Model, x.Route)
			p, source, ok := book.rate(x.Model, x.Route)
			if ok {
				mm.In, mm.Out = p.PerMillion()
				mm.Source = source
			}
			if tariff, ok := book.gateway.Tariffs[x.Model]; ok && x.Route == domain.GatewayRoute && source != "своя" {
				mm.CatalogPricing, mm.Source = catalogPricing(tariff), "шлюз"
			}
			if source != "своя" && book.unscoped[x.Model] && !strings.Contains(v.PriceNote, unscopedPriceNote) {
				v.PriceNote = strings.TrimSpace(v.PriceNote + " " + unscopedPriceNote)
			}
			if !ok && mm.PriceScope == "маршрут неизвестен" && !strings.Contains(v.PriceNote, missingRoutePriceNote) {
				v.PriceNote = strings.TrimSpace(v.PriceNote + " " + missingRoutePriceNote)
			}
		}
		v.Models = append(v.Models, mm)
	}
	return v, nil
}

func catalogPricing(t domain.ModelTariff) string {
	if len(t.Input) == 0 || len(t.Output) == 0 {
		return "incomplete"
	}
	if len(t.Input) > 1 || len(t.Output) > 1 || len(t.CacheRead) > 1 || len(t.CacheWrite) > 1 {
		return "tiered"
	}
	if len(t.CacheRead) > 0 || len(t.CacheWrite) > 0 {
		return "cache"
	}
	return "tiered"
}

// SetModelPrice sets a model's own price per million tokens; пустые вход и
// выход снимают свою цену — снова цена шлюза.
func (d *chatDesk) SetModelPrice(model, in, out string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return fmt.Errorf("%w: модель не указана", desktopconfig.ErrSpend)
	}
	in, out = strings.TrimSpace(in), strings.TrimSpace(out)
	if in != "" || out != "" {
		if _, err := domain.ParseModelPricePerMillion(in, out); err != nil {
			return err
		}
	}
	return d.settings.updateConfig(func(c *desktopconfig.Config) {
		c.Spend.Prices = maps.Clone(c.Spend.Prices) // карта общая с текущим конфигом: правка — на копии
		if id, ok := strings.CutPrefix(model, "@unknown:"); ok && !isScopedPriceKey(id) {
			delete(c.Spend.Prices, id)
		}
		resetGateway := in == "" && out == "" && strings.HasPrefix(model, "@gateway:")
		if in == "" && out == "" && !resetGateway {
			delete(c.Spend.Prices, model)
			return
		}
		if c.Spend.Prices == nil {
			c.Spend.Prices = map[string]desktopconfig.Price{}
		}
		c.Spend.Prices[model] = desktopconfig.Price{In: in, Out: out, UseCatalog: resetGateway}
	})
}

// SetSpendLimit sets the monthly limit in dollars; пусто — без лимита.
func (d *chatDesk) SetSpendLimit(usd string) error {
	usd = strings.TrimSpace(usd)
	if err := desktopconfig.CheckLimit(usd); err != nil {
		return err
	}
	return d.settings.updateConfig(func(c *desktopconfig.Config) { c.Spend.Limit = usd })
}

// deletedChatTitle names a chat that is gone but still has spend in the month.
const deletedChatTitle = "Удаленный чат"

// unreadableChatTitle names a chat whose file is there but does not read.
const unreadableChatTitle = "Чат не читается"

// chatTitle is the title of chat id; чата нет (удален) — общее название,
// файл есть, но не читается — свое: такой чат не удален (ревью #575).
func (d *chatDesk) chatTitle(id string) string {
	rec, err := d.load(id)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return deletedChatTitle
	case err != nil:
		return unreadableChatTitle
	}
	return rec.Title
}

// chatsView is the chats of the month's spend, dearest first, with the share
// of the whole spend.
func (d *chatDesk) chatsView(m usage.Money) []moneyChat {
	out := make([]moneyChat, 0, len(m.Chats))
	total := m.Spend.TotalPico()
	for _, x := range m.Chats {
		pico := x.Spend.TotalPico()
		c := moneyChat{ID: x.Chat, Title: d.chatTitle(x.Chat), Cost: exactDollars(pico), Calls: x.Calls, Spend: spendView(x.Spend)}
		if total.Sign() > 0 {
			c.Share, _ = new(big.Rat).SetFrac(pico, total).Float64()
		}
		out = append(out, c)
	}
	return out
}
