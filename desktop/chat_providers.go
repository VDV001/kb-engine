package main

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/adapter/modelprices"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

var errProviderSelection = errors.New("поставщик недоступен для этой модели — обновите список поставщиков")

type providerEndpointList func(context.Context, string) ([]modelprices.ProviderEndpoint, error)

type chatProviderRoutingView struct {
	Supported bool                           `json:"supported"`
	Scope     string                         `json:"scope"`
	Model     string                         `json:"model"`
	Mode      string                         `json:"mode"`
	Provider  string                         `json:"provider"`
	Providers []modelprices.ProviderEndpoint `json:"providers"`
	Note      string                         `json:"note,omitempty"`
}

func routingGateway(address string) bool {
	return strings.TrimRight(address, "/") == pricesURL
}

func (f *folderSettings) providerRuleLocked(c desktopconfig.Chat) desktopconfig.ChatProviderRoute {
	return f.cfg.ChatProviders[pickerEndpoint(f.path, c.URL)][c.Model]
}

func (d *chatDesk) providerOptions(model string) ([]modelprices.ProviderEndpoint, error) {
	if d.gatewayEndpoints == nil {
		return nil, errProviderSelection
	}
	ctx, cancel := context.WithTimeout(context.Background(), pricesTimeout)
	defer cancel()
	started := time.Now()
	rows, err := d.gatewayEndpoints(ctx, model)
	d.rememberCostEndpoints(model, started, rows, err)
	return rows, err
}

// ChatProviderRouting returns the saved rule and current public gateway rates.
func (a *App) ChatProviderRouting() (chatProviderRoutingView, error) {
	d := a.chat
	f := d.settings
	f.mu.Lock()
	c, scope := f.cfg.Chat.WithDefaults(), d.providerScopeLocked()
	pending := f.cfg.ChatKeyPending
	f.mu.Unlock()
	v := chatProviderRoutingView{Supported: routingGateway(c.URL), Scope: scope, Model: c.Model,
		Providers: []modelprices.ProviderEndpoint{}}
	if !v.Supported {
		return v, nil
	}
	if pending {
		return chatProviderRoutingView{}, errChatKeyPending
	}
	rows, err := d.providerOptions(c.Model)
	if err != nil {
		v.Note = "Не удалось получить список поставщиков. Проверьте точный ID модели или обновите список."
	} else {
		v.Providers = append(v.Providers, rows...)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !d.providerScopeMatches(scope, c.Model) {
		return chatProviderRoutingView{}, errPickerChanged
	}
	rule := f.providerRuleLocked(c)
	v.Mode, v.Provider = rule.Mode, rule.Provider
	if v.Note == "" && len(rows) == 0 {
		v.Note = "В каталоге нет подтверждённых поставщиков для этой модели."
	}
	if v.Note == "" && v.Provider != "" && !providerAvailable(rows, v.Provider) {
		v.Note = "Сохранённый поставщик сейчас недоступен. Можно выбрать другой маршрут."
	}
	return v, nil
}

// providerScopeMatches checks the active connection and model with settings.mu held.
func (d *chatDesk) providerScopeMatches(scope, model string) bool {
	f := d.settings
	c := f.cfg.Chat.WithDefaults()
	return scope == d.providerScopeLocked() && model == c.Model && routingGateway(c.URL) && !f.cfg.ChatKeyPending
}

func (d *chatDesk) providerScopeLocked() string {
	return d.pickerScopeLocked() + ":" + d.pickerSeed + ":" + strconv.FormatUint(d.providerRevision, 10)
}

func providerAvailable(rows []modelprices.ProviderEndpoint, provider string) bool {
	return slices.ContainsFunc(rows, func(row modelprices.ProviderEndpoint) bool {
		return row.Provider == provider && row.Availability == "available"
	})
}

// SetChatProviderRouting saves a rule and returns the scope for the next write.
func (a *App) SetChatProviderRouting(scope, model, mode, provider string) (string, error) {
	rule := desktopconfig.ChatProviderRoute{Mode: mode, Provider: provider}
	if err := (llm.ProviderPolicy{Mode: mode, Provider: provider}).Check(); err != nil {
		return "", errors.New("выберите режим маршрута и поставщика из списка")
	}
	d := a.chat
	f := d.settings
	f.mu.Lock()
	matches := d.providerScopeMatches(scope, model)
	f.mu.Unlock()
	if !matches {
		return "", errPickerChanged
	}
	if provider != "" {
		rows, err := d.providerOptions(model)
		if err != nil || !providerAvailable(rows, provider) {
			return "", errProviderSelection
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !d.providerScopeMatches(scope, model) {
		return "", errPickerChanged
	}
	if err := f.saveProviderRuleLocked(model, rule); err != nil {
		return "", err
	}
	d.providerRevision++
	return d.providerScopeLocked(), nil
}

func (f *folderSettings) saveProviderRuleLocked(model string, rule desktopconfig.ChatProviderRoute) error {
	next := f.cfg
	endpoint := pickerEndpoint(f.path, next.Chat.WithDefaults().URL)
	rules := next.ChatProviders[endpoint]
	if rules[model] == rule {
		return nil
	}
	next.ChatProviders = make(map[string]map[string]desktopconfig.ChatProviderRoute, len(f.cfg.ChatProviders)+1)
	maps.Copy(next.ChatProviders, f.cfg.ChatProviders)
	copied := make(map[string]desktopconfig.ChatProviderRoute, len(rules)+1)
	maps.Copy(copied, rules)
	if rule.Mode == "" {
		delete(copied, model)
	} else {
		copied[model] = rule
	}
	if len(copied) == 0 {
		delete(next.ChatProviders, endpoint)
	} else {
		next.ChatProviders[endpoint] = copied
	}
	return f.saveConfigLocked(next)
}

// modelFor pairs the credential and routing rule from the same connection snapshot.
func (d *chatDesk) modelFor(c desktopconfig.Chat) (chat.Model, error) {
	return d.prepareChatModel(c, nil)
}

// prepareChatModel can capture the quote alongside the route used by the request.
func (d *chatDesk) prepareChatModel(c desktopconfig.Chat, cost *costQuoteSettings) (chat.Model, error) {
	f := d.settings
	f.mu.Lock()
	key, err := f.chatKeyForLocked(c.URL)
	rule := f.providerRuleLocked(c)
	if cost != nil {
		*cost = d.costSettingsLocked(c)
	}
	f.mu.Unlock()
	key, err = modelKeyResult(c, key, err)
	if err != nil {
		return nil, err
	}
	model := d.model(c, key)
	if rule == (desktopconfig.ChatProviderRoute{}) {
		return model, nil
	}
	policy := llm.ProviderPolicy{Mode: rule.Mode, Provider: rule.Provider}
	client, ok := model.(llm.Client)
	if !ok || !routingGateway(c.URL) || policy.Check() != nil {
		return nil, llm.ErrProviderRoute
	}
	client.ProviderPolicy = policy
	return client, nil
}
