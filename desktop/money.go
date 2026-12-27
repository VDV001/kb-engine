package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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

func (b ownFirst) ResolvePrice(c domain.ModelCall) (string, domain.ModelPrice, bool) {
	id := c.Model()
	if c.Route() == domain.GatewayRoute {
		id, _ = b.index.Resolve(id)
	}
	p, _, ok := b.rate(id, c.Route())
	return id, p, ok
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
	book := newModelBook(gw, own)
	book.catalogOnly = catalogOnly
	if err != nil {
		return book, err.Error()
	}
	return book, ""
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

type moneyGroup struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Cost  float64 `json:"cost"` // долларов
	Calls int     `json:"calls"`
}

// moneyChat is one chat in the month's spend (#541): Share — доля общего
// расхода месяца (0..1).
type moneyChat struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Cost  float64 `json:"cost"`
	Calls int     `json:"calls"`
	Share float64 `json:"share"`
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
	Priceable bool   `json:"priceable"`
	Source    string `json:"source"` // «своя», «шлюз» или пусто — цены нет
	In        string `json:"in"`     // долларов за 1 млн токенов
	Out       string `json:"out"`
}

// moneyView is the month's spend for the page; доллары — только для показа,
// считается все в пикодолларах.
type moneyView struct {
	Month       string       `json:"month"`
	DaysPassed  int          `json:"daysPassed"`
	DaysInMonth int          `json:"daysInMonth"`
	Spent       float64      `json:"spent"`
	Forecast    float64      `json:"forecast"`
	Days        []float64    `json:"days"`
	Purposes    []moneyGroup `json:"purposes"`
	Models      []moneyModel `json:"models"`
	Chats       []moneyChat  `json:"chats"`
	Uncounted   int          `json:"uncounted"`
	Unpriced    int          `json:"unpriced"`
	Limit       string       `json:"limit"`
	PriceNote   string       `json:"priceNote"` // почему цены шлюза не свежие
}

const picoPerDollar = 1e12

func dollars(pico int64) float64 { return float64(pico) / picoPerDollar }

// StatsMoney returns the spend of the current month.
func (d *chatDesk) StatsMoney() (moneyView, error) {
	if d.calls == nil {
		return moneyView{}, errors.New("журнал вызовов модели не ведется")
	}
	calls, _, err := d.calls.Load()
	if err != nil {
		return moneyView{}, err
	}
	d.settings.mu.Lock()
	spend, chatURL := d.settings.cfg.Spend, d.settings.cfg.Chat.WithDefaults().URL
	d.settings.mu.Unlock()
	v := moneyView{Limit: spend.Limit, Purposes: []moneyGroup{}, Models: []moneyModel{}, Chats: []moneyChat{}}
	history := slices.ContainsFunc(calls, func(c domain.ModelCall) bool {
		return c.Route() == domain.GatewayRoute
	})
	book, note := d.modelBook(chatURL, spend, history)
	v.PriceNote = note
	m := usage.NewMoney(calls, d.now(), book)
	v.Month, v.DaysPassed, v.DaysInMonth = m.Month, m.DaysPassed, m.DaysInMonth
	v.Spent, v.Forecast, v.Uncounted, v.Unpriced = dollars(m.Spent), dollars(m.Forecast), m.Uncounted, m.Unpriced
	for _, x := range m.Days {
		v.Days = append(v.Days, dollars(x))
	}
	for _, p := range m.Purposes {
		v.Purposes = append(v.Purposes, moneyGroup{string(p.Purpose), purposeTitles[p.Purpose], dollars(p.Cost), p.Calls})
	}
	v.Chats = d.chatsView(m)
	for _, x := range m.Models {
		mm := moneyModel{ID: x.Model, Route: x.Route, LogIDs: x.LogIDs, Cost: dollars(x.Cost), Calls: x.Calls, Priced: x.Priced, Priceable: x.Counted > 0}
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
	for _, x := range m.Chats {
		c := moneyChat{ID: x.Chat, Title: d.chatTitle(x.Chat), Cost: dollars(x.Cost), Calls: x.Calls}
		if m.Spent > 0 {
			c.Share = float64(x.Cost) / float64(m.Spent)
		}
		out = append(out, c)
	}
	return out
}
