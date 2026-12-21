package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/telegram"
)

type telegramConnectionInput struct {
	ChatID string `json:"chatId"`
	Token  string `json:"token"`
}

type telegramConnectionView struct {
	ChatID      string `json:"chatId"`
	HasToken    bool   `json:"hasToken"`
	Status      string `json:"status"`
	LastError   string `json:"lastError"`
	OzonEnabled bool   `json:"ozonEnabled"`
	OzonReady   bool   `json:"ozonReady"`
}

func (a *App) TelegramConnection() telegramConnectionView {
	return a.ozonTelegram.connectionView()
}

func (a *App) TelegramConnectionSave(in telegramConnectionInput) error {
	return a.ozonTelegram.saveConnection(in)
}

func (a *App) TelegramConnectionTest() error {
	return a.ozonTelegram.test(a.ctx)
}

// TelegramConnectionProbe sends a fixed test message to the supplied destination
// without saving a token, changing the subscription or enabling auto-delivery.
func (a *App) TelegramConnectionProbe(in telegramConnectionInput) error {
	return a.ozonTelegram.probeConnection(a.ctx, in)
}

func (d *ozonTelegramDesk) probeConnection(ctx context.Context, in telegramConnectionInput) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	chat, err := strconv.ParseInt(strings.TrimSpace(in.ChatID), 10, 64)
	if err != nil || chat == 0 {
		return errors.New("введите числовой ID чата Telegram")
	}
	token := strings.TrimSpace(in.Token)
	if token == "" {
		token, err = d.token()
		if err != nil {
			return err
		}
	}
	if !telegram.ValidToken(token) {
		return errors.New("проверьте формат токена бота Telegram")
	}
	if err = d.send(ctx, token, chat, ozonTelegramTest); err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), token, "[скрыто]"))
	}
	return nil
}

// TelegramConnectionDiscover reads recent /start chats without saving the token or changing the destination.
func (a *App) TelegramConnectionDiscover(token string) ([]telegram.ChatDestination, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		var err error
		token, err = a.ozonTelegram.token()
		if err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	return (telegram.Client{}).DiscoverChats(ctx, token)
}

// Both subscriptions share the destination lock and transport.
func (d *ozonTelegramDesk) connectionView() telegramConnectionView {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.settings.snapshot().cfg
	cfg := current.TelegramDestination()
	view := telegramConnectionView{Status: cfg.TestStatus, LastError: cfg.TestError, OzonEnabled: current.OzonTelegram.Enabled, OzonReady: current.OzonTelegram.ShopID != "" || current.OzonTelegram.AdsID != ""}
	if cfg.ChatID != 0 {
		view.ChatID = strconv.FormatInt(cfg.ChatID, 10)
	}
	_, err := d.token()
	view.HasToken = err == nil
	if err != nil {
		view.Status = err.Error()
	} else if cfg.ChatID == 0 {
		view.Status = "Укажите ID чата Telegram."
	} else if view.Status == "" {
		view.Status = "Настройки сохранены. Можно отправить тест."
	}
	return view
}

func (d *ozonTelegramDesk) saveConnection(in telegramConnectionInput) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	chat, err := strconv.ParseInt(strings.TrimSpace(in.ChatID), 10, 64)
	if err != nil || chat == 0 {
		return errors.New("введите числовой ID чата Telegram")
	}
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	undo, changed, err := d.stageToken(strings.TrimSpace(in.Token), true)
	if err != nil {
		return err
	}
	next := f.cfg
	destination := next.TelegramDestination()
	if changed || destination.ChatID != chat {
		resetTelegramDelivery(&next.OzonTelegram)
		// A new recipient requires explicit opt-in in the subscription UI.
		next.OzonTelegram.Enabled = false
		destination = desktopconfig.TelegramConnection{ChatID: chat, Revision: destination.Revision + 1}
		next.ProblemsTelegram.ResetDestination(destination.Revision)
		d.problemsStatus = ""
	}
	next.Telegram = &destination
	next.OzonTelegram.ChatID = chat // compatibility with previous DVK versions
	if err := f.saveConfigLocked(next); err != nil {
		return errors.Join(errors.New("настройки Telegram не удалось сохранить"), undo())
	}
	d.checkStatus = ""
	return nil
}

func resetTelegramDelivery(cfg *desktopconfig.OzonTelegram) {
	cfg.Seen, cfg.Summaries = nil, nil
	cfg.LastSent, cfg.LastError = time.Time{}, ""
	cfg.UnconfirmedUntil = time.Time{}
	cfg.AwaitingDeliveryCheck = false
}
