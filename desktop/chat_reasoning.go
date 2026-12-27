package main

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/modelprices"
)

const openRouterURL = "https://openrouter.ai/api/v1"

var errReasoningUnconfirmed = errors.New("уровень рассуждения не подтверждён для этой модели и подключения — обновите список или выберите «По умолчанию»")

type chatReasoningView struct {
	Scope   string   `json:"scope"`
	Model   string   `json:"model"`
	Options []string `json:"options"`
	Effort  string   `json:"effort"`
	Note    string   `json:"note,omitempty"`
}

func openRouterCatalog(dir string) *modelprices.Cache {
	return &modelprices.Cache{Path: filepath.Join(filepath.Dir(dir), "openrouter-models.json"), BaseURL: openRouterURL, Now: time.Now}
}

func isOpenRouter(address string) bool {
	u, err := url.Parse(strings.TrimSpace(address))
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, "openrouter.ai") &&
		strings.TrimRight(u.Path, "/") == "/api/v1" && u.User == nil
}

func (d *chatDesk) reasoningOptions(ctx context.Context, c desktopconfig.Chat) ([]string, error) {
	var models priceList
	switch {
	case isGateway(c.URL):
		models = d.prices
	case isOpenRouter(c.URL):
		models = d.openRouterModels
	}
	if models == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pricesTimeout)
	defer cancel()
	catalog, err := models(ctx)
	if err != nil {
		return nil, err
	}
	return catalog.ReasoningEfforts[c.Model], nil
}

// ChatReasoning reports the confirmed levels for the active connection and literal model.
func (a *App) ChatReasoning() (chatReasoningView, error) {
	d := a.chat
	f := d.settings
	f.mu.Lock()
	c, scope := f.cfg.Chat.WithDefaults(), d.pickerScopeLocked()
	v := chatReasoningView{
		Scope: scope, Model: c.Model, Options: []string{},
	}
	f.mu.Unlock()
	options, err := d.reasoningOptions(context.Background(), c)
	if err != nil {
		v.Note = "Не удалось проверить поддерживаемые уровни рассуждения."
	} else {
		v.Options = append(v.Options, options...)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if scope != d.pickerScopeLocked() || c.Model != f.cfg.Chat.WithDefaults().Model {
		return chatReasoningView{}, errPickerChanged
	}
	v.Effort = f.cfg.ChatReasoning[pickerEndpoint(f.path, c.URL)][c.Model]
	if v.Note == "" && v.Effort != "" && !slices.Contains(options, v.Effort) {
		v.Note = errReasoningUnconfirmed.Error()
	}
	return v, nil
}

// SetChatReasoning saves one model preference after rechecking its route.
func (a *App) SetChatReasoning(scope, model, effort string) error {
	d := a.chat
	f := d.settings
	f.mu.Lock()
	c := f.cfg.Chat.WithDefaults()
	current := scope == d.pickerScopeLocked() && model == c.Model
	f.mu.Unlock()
	if !current {
		return errPickerChanged
	}
	if effort != "" {
		options, err := d.reasoningOptions(context.Background(), c)
		if err != nil || !slices.Contains(options, effort) {
			return errReasoningUnconfirmed
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if scope != d.pickerScopeLocked() || model != f.cfg.Chat.WithDefaults().Model {
		return errPickerChanged
	}
	next := f.cfg
	endpoint := pickerEndpoint(f.path, c.URL)
	stored := next.ChatReasoning[endpoint]
	if stored[model] == effort {
		return nil
	}
	next.ChatReasoning = make(map[string]map[string]string, len(f.cfg.ChatReasoning)+1)
	maps.Copy(next.ChatReasoning, f.cfg.ChatReasoning)
	settings := make(map[string]string, len(stored)+1)
	maps.Copy(settings, stored)
	if effort == "" {
		delete(settings, model)
	} else {
		settings[model] = effort
	}
	if len(settings) == 0 {
		delete(next.ChatReasoning, endpoint)
	} else {
		next.ChatReasoning[endpoint] = settings
	}
	return f.saveConfigLocked(next)
}

func (d *chatDesk) reasoningForTurn(ctx context.Context, c desktopconfig.Chat) (string, error) {
	f := d.settings
	f.mu.Lock()
	effort := f.cfg.ChatReasoning[pickerEndpoint(f.path, c.URL)][c.Model]
	f.mu.Unlock()
	if effort == "" {
		return "", nil
	}
	options, err := d.reasoningOptions(ctx, c)
	if err != nil || !slices.Contains(options, effort) {
		return "", errReasoningUnconfirmed
	}
	return effort, nil
}
