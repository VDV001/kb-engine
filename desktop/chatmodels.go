package main

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

// Быстрый выбор модели в поле чата (#584): чип под полем открывает список —
// последние модели из журнала вызовов и все модели шлюза с ценой; кнопка
// «Настройки чата» слева ведет в настройки (адрес, ключ, кто ищет).

// recentModels — сколько последних моделей показывать сверху.
const recentModels = 3

// Unlike cache serialization, Wails always receives all four flag names.
type pickerCapabilities struct {
	Tools            bool `json:"tools"`
	ImageInput       bool `json:"imageInput"`
	StructuredOutput bool `json:"structuredOutput"`
	Reasoning        bool `json:"reasoning"`
}

// modelChoice — модель в списке и ее цена за миллион токенов, $; пусто — цена неизвестна.
type modelChoice struct {
	Capabilities pickerCapabilities `json:"capabilities"`
	Unavailable  bool               `json:"unavailable"`
	Tiered       bool               `json:"tiered"`
	InRange      string             `json:"inRange"`
	OutRange     string             `json:"outRange"`
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Catalog      bool               `json:"catalog,omitzero"`
	In           string             `json:"in"`
	Out          string             `json:"out"`
	Own          bool               `json:"own"` // цена своя, из «Статистики»
}

// modelsView — что показывает список: текущая, последние и все.
type modelsView struct {
	Connection string        `json:"connection"`
	Scope      string        `json:"scope"`
	Favorites  []string      `json:"favorites"`
	Current    string        `json:"current"`
	Gateway    bool          `json:"gateway"` // адрес чата — шлюз Vercel: в списке все его модели
	Recent     []modelChoice `json:"recent"`
	All        []modelChoice `json:"all"`
	PriceNote  string        `json:"priceNote"`
	Phone      []string      `json:"phone"`  // «Телефону: разрешить» (#657)
	Second     string        `json:"second"` // вторая, второстепенная модель чата (#678)
}

// isGateway reports whether the chat address is the Vercel AI Gateway, чьи
// модели и цены знает окно; у другого адреса (Ollama, свой сервер) — свои имена.
func isGateway(chatURL string) bool {
	u, err := url.Parse(strings.TrimSpace(chatURL))
	g, _ := url.Parse(pricesURL)
	return err == nil && u.Scheme == g.Scheme && strings.EqualFold(u.Host, g.Host) &&
		strings.TrimRight(u.Path, "/") == g.Path && u.User == nil
}

func modelRoute(chatURL string) domain.ModelRoute {
	if isGateway(chatURL) {
		return domain.GatewayRoute
	}
	return domain.CustomRoute
}

func modelChoices(current, chatURL string, calls []domain.ModelCall, book ownFirst) modelsView {
	v := modelsView{Current: current, Gateway: isGateway(chatURL), Recent: []modelChoice{}, All: []modelChoice{}}
	if !v.Gateway {
		book = newModelBook(domain.ModelCatalog{}, book.own)
	}
	labels := map[string]string{}
	var recentIDs []string
	route := modelRoute(chatURL)
	choice := func(id string) modelChoice {
		_, known := book.index.Resolve(id)
		m := modelChoice{
			ID: id, Name: cmp.Or(book.gateway.Names[id], labels[id]),
			Catalog:      known && !book.gateway.ExactOnly,
			Capabilities: pickerCapabilities(book.gateway.Capabilities[id]),
		}
		if p, source, ok := book.rate(id, route); ok {
			m.In, m.Out = p.PerMillion()
			m.Own = source == "своя"
		}
		if tariff, ok := book.gateway.Tariffs[id]; ok && !m.Own {
			m.In, m.InRange = pickerRates(tariff.Input, m.In)
			m.Out, m.OutRange = pickerRates(tariff.Output, m.Out)
			m.Tiered = len(tariff.Input) > 1 || len(tariff.Output) > 1
		}
		return m
	}
	ids := map[string]bool{}
	// Keep the raw current setting until an explicit pick, even if its row resolves.
	used, skipped := usedModels(calls, route, book.index)
	if skipped {
		v.PriceNote = "Для старых вызовов с коротким именем неизвестен маршрут. Выберите точный ID в каталоге."
	}
	for _, model := range append([]string{current}, used...) {
		if model == "" {
			continue
		}
		id, known := book.index.Resolve(model)
		if id != model && labels[id] == "" {
			labels[id] = model
		}
		if ids[id] {
			continue
		}
		ids[id] = true
		if v.Gateway && !known && (model == current || !strings.Contains(model, "/")) {
			v.PriceNote = "Для некоторых записей нет однозначного совпадения в каталоге. Найдите модель и выберите полный ID поставщика."
		}
		if len(recentIDs) < recentModels {
			recentIDs = append(recentIDs, id)
		}
	}
	for _, id := range recentIDs {
		m := choice(id)
		if book.unscoped[id] && !m.Own && !strings.Contains(v.PriceNote, unscopedPriceNote) {
			v.PriceNote = strings.TrimSpace(v.PriceNote + " " + unscopedPriceNote)
		}
		v.Recent = append(v.Recent, m)
	}
	for key := range book.own {
		if id, ok := strings.CutPrefix(key, "@"+string(route)+":"); ok {
			id, _ = book.index.Resolve(id)
			ids[id] = true
		}
	}
	for id := range book.gateway.Prices {
		ids[id] = true
	}
	for id := range book.gateway.Tariffs {
		ids[id] = true
	}
	for id := range book.gateway.Names {
		ids[id] = true
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		v.All = append(v.All, choice(id))
	}
	return v
}

// usedModels lists raw IDs newest first. Deduplicate after catalog resolution.
func usedModels(calls []domain.ModelCall, route domain.ModelRoute, index domain.ModelIndex) ([]string, bool) {
	byTime := slices.Clone(calls)
	slices.SortStableFunc(byTime, func(a, b domain.ModelCall) int { return b.At().Compare(a.At()) })
	var out []string
	var skipped bool
	for _, c := range byTime {
		// Keep legacy IDs for exact lookups. An old label cannot attest
		// to which endpoint received it, even if today's catalog is unique.
		if c.Route() == "" && route == domain.GatewayRoute {
			if id, ok := index.Resolve(c.Model()); ok && id != c.Model() {
				skipped = true
				continue
			}
		}
		if c.Route() != "" && c.Route() != route {
			continue
		}
		if m := c.Model(); m != "" {
			out = append(out, m)
		}
	}
	return out, skipped
}

// pickerRates uses the first tier for ordering and shows the full range.
func pickerRates(tiers []domain.TokenTier, flat string) (base, spread string) {
	if len(tiers) == 0 {
		return flat, ""
	}
	lo, hi := tiers[0].Pico, tiers[0].Pico
	for _, t := range tiers {
		lo, hi = min(lo, t.Pico), max(hi, t.Pico)
	}
	format := func(pico int64) string {
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%06d", pico/1_000_000, pico%1_000_000), "0"), ".")
	}
	if lo == hi {
		return format(lo), format(lo)
	}
	return format(tiers[0].Pico), format(lo) + "–" + format(hi)
}

func chatConnection(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "Свой сервер"
	}
	// Some proxies put the access token in a path segment.
	return u.Scheme + "://" + u.Host
}

func pickerEndpoint(profile, address string) string {
	endpoint := profile + "\x00" + strings.TrimRight(strings.TrimSpace(address), "/")
	return fmt.Sprintf("%x", sha256.Sum256([]byte(endpoint)))
}

// pickerScopeLocked binds the open list to the profile and connection.
// A credential operation rotates the random revision, even on the same host.
func (d *chatDesk) pickerScopeLocked() string {
	f := d.settings
	revision := cmp.Or(f.cfg.ChatPicker.Revision, d.pickerSeed)
	endpoint := pickerEndpoint(f.path, f.cfg.Chat.WithDefaults().URL)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(endpoint+"\x00"+revision)))
}

var errPickerChanged = errors.New("подключение изменилось, откройте список моделей заново")
var errUnavailable = errors.New("модель недоступна, обновите список моделей")

// Models returns the quick picker list; цены шлюза — из кэша, без них список остается.
func (d *chatDesk) Models() (modelsView, error) {
	d.settings.mu.Lock()
	c, spend := d.settings.cfg.Chat.WithDefaults(), d.settings.cfg.Spend
	scope := d.pickerScopeLocked()
	d.settings.mu.Unlock()
	var calls []domain.ModelCall
	if d.calls != nil {
		var err error
		if calls, _, err = d.calls.Load(); err != nil {
			return modelsView{}, err
		}
	}
	book, note := d.modelBook(c.URL, spend, false)
	v := modelChoices(c.Model, c.URL, calls, book)
	if len(v.Recent) > 0 && c.Model != v.Recent[0].ID {
		v.PriceNote += " В настройках сохранено «" + c.Model + "». Выберите " + v.Recent[0].ID + ", чтобы отправлять этот ID в запросах."
	}
	v.PriceNote = strings.TrimSpace(note + " " + v.PriceNote)
	v.Connection, v.Scope = chatConnection(c.URL), scope
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	if scope != d.pickerScopeLocked() || c.Model != f.cfg.Chat.WithDefaults().Model {
		return modelsView{}, errPickerChanged
	}
	v.Phone = append([]string{}, f.cfg.Chat.PhoneModels...)
	v.Second = f.cfg.Chat.SecondModel
	v.Favorites = append([]string{}, f.cfg.ChatPicker.Favorites[pickerEndpoint(f.path, c.URL)]...)
	d.pickerIDs = v.includeFavorites()
	return v, nil
}

// User rates and history cannot attest to availability on the gateway.
// Custom servers have no catalog, so use their literal picker rows.
func (v *modelsView) includeFavorites() map[string]bool {
	available := make(map[string]bool, len(v.All))
	for _, m := range v.All {
		available[m.ID] = !v.Gateway || m.Catalog
	}
	missing := make(map[string]bool)
	for _, id := range v.Favorites {
		if _, present := available[id]; !present {
			v.All = append(v.All, modelChoice{ID: id, Unavailable: v.Gateway})
			available[id] = !v.Gateway
		}
		if !available[id] {
			missing[id] = true
		}
	}
	if len(missing) > 0 {
		for i, m := range v.All {
			if missing[m.ID] {
				v.All[i] = modelChoice{ID: m.ID, Unavailable: true}
			}
		}
		v.Recent = slices.DeleteFunc(v.Recent, func(m modelChoice) bool { return missing[m.ID] })
	}
	return available
}

func (d *chatDesk) setFavorite(scope, id string, on bool) error {
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	if scope != d.pickerScopeLocked() {
		return errPickerChanged
	}
	if strings.TrimSpace(id) == "" {
		return domain.ErrNoChatModel
	}
	next := f.cfg
	endpoint := pickerEndpoint(f.path, next.Chat.WithDefaults().URL)
	ids := next.ChatPicker.Favorites[endpoint]
	i := slices.Index(ids, id)
	if on == (i >= 0) {
		return nil
	}
	if on && !d.pickerIDs[id] {
		return errUnavailable
	}
	favorites := maps.Clone(next.ChatPicker.Favorites)
	if favorites == nil {
		favorites = make(map[string][]string)
	}
	if on {
		favorites[endpoint] = append(slices.Clone(ids), id)
	} else if len(ids) == 1 {
		delete(favorites, endpoint)
	} else {
		favorites[endpoint] = slices.Delete(slices.Clone(ids), i, i+1)
	}
	next.ChatPicker.Favorites = favorites
	next.ChatPicker.Revision = cmp.Or(next.ChatPicker.Revision, d.pickerSeed)
	return f.saveConfigLocked(next)
}

// SetModel saves only the chat model; адрес, ключ и остальное остаются.
func (d *chatDesk) SetModel(model string) error {
	return d.chooseModel("", model)
}

func (d *chatDesk) chooseModel(scope, model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return domain.ErrNoChatModel
	}
	d.settings.mu.Lock()
	defer d.settings.mu.Unlock()
	c := d.settings.cfg.Chat
	if scope != "" && scope != d.pickerScopeLocked() {
		return errPickerChanged
	}
	// Explicit custom IDs remain possible. A missing favorite cannot become a typed pick.
	favorites := d.settings.cfg.ChatPicker.Favorites[pickerEndpoint(d.settings.path, c.WithDefaults().URL)]
	if scope != "" && !d.pickerIDs[model] && slices.Contains(favorites, model) {
		return errUnavailable
	}
	c.Model = model
	if c.SecondModel == model { // вторая, ставшая главной, — уже не вторая
		c.SecondModel = ""
	}
	return d.saveChatLocked(c, "")
}

// SetPhoneModel allows or forbids the phone model (#657, «Телефону: разрешить»):
// меняется только список разрешенного, модель окна — нет.
func (d *chatDesk) SetPhoneModel(model string, allow bool) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return domain.ErrNoChatModel
	}
	d.settings.mu.Lock()
	defer d.settings.mu.Unlock()
	c := d.settings.cfg.Chat
	c.PhoneModels = slices.DeleteFunc(slices.Clone(c.PhoneModels), func(m string) bool { return m == model })
	if allow {
		c.PhoneModels = append(c.PhoneModels, model)
	}
	return d.saveChatLocked(c, "")
}
