package main

import (
	"cmp"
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

// modelChoice — модель в списке и ее цена за миллион токенов, $; пусто — цена неизвестна.
type modelChoice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Catalog bool   `json:"catalog,omitzero"`
	In      string `json:"in"`
	Out     string `json:"out"`
	Own     bool   `json:"own"` // цена своя, из «Статистики»
}

// modelsView — что показывает список: текущая, последние и все.
type modelsView struct {
	Current   string        `json:"current"`
	Gateway   bool          `json:"gateway"` // адрес чата — шлюз Vercel: в списке все его модели
	Recent    []modelChoice `json:"recent"`
	All       []modelChoice `json:"all"`
	PriceNote string        `json:"priceNote"`
	Phone     []string      `json:"phone"`  // «Телефону: разрешить» (#657)
	Second    string        `json:"second"` // вторая, второстепенная модель чата (#678)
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
	if !v.Gateway && len(book.gateway.Prices)+len(book.gateway.Names) > 0 {
		book = newModelBook(domain.ModelCatalog{}, book.own)
	}
	labels := map[string]string{}
	var recentIDs []string
	route := modelRoute(chatURL)
	choice := func(id string) modelChoice {
		_, known := book.index.Resolve(id)
		m := modelChoice{ID: id, Name: cmp.Or(book.gateway.Names[id], labels[id]), Catalog: known && !book.gateway.ExactOnly}
		if p, source, ok := book.rate(id, route); ok {
			m.In, m.Out = p.PerMillion()
			m.Own = source == "своя"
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
		if v.Gateway && book.conflicts[id] && !m.Own {
			v.PriceNote = strings.TrimSpace(v.PriceNote + " Своя цена по короткому имени может относиться к другому серверу. Задайте цену по полному ID в разделе «Деньги».")
		}
		v.Recent = append(v.Recent, m)
	}
	for key := range book.own {
		if id, ok := strings.CutPrefix(key, "@"+string(route)+":"); ok {
			ids[id] = true
		} else if !strings.HasPrefix(key, "@") && legacyPriceRoute(key) == route {
			ids[key] = true
		}
	}
	for id := range book.gateway.Prices {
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

// Models returns the quick picker list; цены шлюза — из кэша, без них список остается.
func (d *chatDesk) Models() (modelsView, error) {
	d.settings.mu.Lock()
	c, spend := d.settings.cfg.Chat.WithDefaults(), d.settings.cfg.Spend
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
	v.Phone = append([]string{}, c.PhoneModels...)
	v.Second = c.SecondModel
	return v, nil
}

// SetModel saves only the chat model; адрес, ключ и остальное остаются.
func (d *chatDesk) SetModel(model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return domain.ErrNoChatModel
	}
	d.phoneMu.Lock() // чтение-запись настроек: смена главной не теряет соседнее переключение
	defer d.phoneMu.Unlock()
	d.settings.mu.Lock()
	c := d.settings.cfg.Chat
	d.settings.mu.Unlock()
	c.Model = model
	if c.SecondModel == model { // вторая, ставшая главной, — уже не вторая
		c.SecondModel = ""
	}
	return d.SetSettings(c, "")
}

// SetPhoneModel allows or forbids the phone model (#657, «Телефону: разрешить»):
// меняется только список разрешенного, модель окна — нет.
func (d *chatDesk) SetPhoneModel(model string, allow bool) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return domain.ErrNoChatModel
	}
	d.phoneMu.Lock() // чтение-запись списка: два переключателя разом не теряют друг друга
	defer d.phoneMu.Unlock()
	d.settings.mu.Lock()
	c := d.settings.cfg.Chat
	d.settings.mu.Unlock()
	c.PhoneModels = slices.DeleteFunc(slices.Clone(c.PhoneModels), func(m string) bool { return m == model })
	if allow {
		c.PhoneModels = append(c.PhoneModels, model)
	}
	return d.SetSettings(c, "")
}
