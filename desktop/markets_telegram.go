package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/telegram"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

const (
	ozonTelegramAccount = "ozon-attention-telegram-bot"
	ozonTelegramEvery   = 15 * time.Minute
	// Alert windows age out of EvaluateAttention after 48 hours.
	ozonTelegramKeep        = 96 * time.Hour
	ozonTelegramTest        = "DVK · тестовое уведомление Ozon. Бот может отправлять сообщения в этот чат."
	ozonTelegramUnconfirmed = "Доставка не подтверждена. DVK не повторяет попытку для этих сигналов."
)

type telegramSettingsInput struct {
	Enabled bool   `json:"enabled"`
	ShopID  string `json:"shopId"`
	AdsID   string `json:"adsId"`
	ChatID  string `json:"chatId"`
	Token   string `json:"token"`
}

type telegramSettingsView struct {
	Enabled     bool   `json:"enabled"`
	ShopID      string `json:"shopId"`
	AdsID       string `json:"adsId"`
	ChatID      string `json:"chatId"`
	LastSent    string `json:"lastSent"`
	LastError   string `json:"lastError"`
	CheckStatus string `json:"checkStatus"`
}

type ozonTelegramDesk struct {
	settings *folderSettings
	send     func(context.Context, string, int64, string) error
	evaluate func(time.Time, string, string) attentionView
	now      func() time.Time

	mu          sync.Mutex // настройки, тест и фоновая отправка последовательно
	checkStatus string
}

func (a *App) MarketsOzonTelegram() telegramSettingsView {
	return a.ozonTelegram.view()
}

func (a *App) MarketsOzonTelegramSave(in telegramSettingsInput) error {
	return a.ozonTelegram.save(in)
}

func (a *App) MarketsOzonTelegramTest() error {
	return a.ozonTelegram.test(a.ctx)
}

func (d *ozonTelegramDesk) config() desktopconfig.OzonTelegram {
	return d.settings.snapshot().cfg.OzonTelegram
}

func (d *ozonTelegramDesk) view() telegramSettingsView {
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.config()
	out := telegramSettingsView{Enabled: cfg.Enabled, ShopID: cfg.ShopID, AdsID: cfg.AdsID,
		LastError: cfg.LastError, CheckStatus: d.checkStatus}
	if cfg.ChatID != 0 {
		out.ChatID = strconv.FormatInt(cfg.ChatID, 10)
	}
	if !cfg.LastSent.IsZero() {
		out.LastSent = cfg.LastSent.Format(time.RFC3339)
	}
	return out
}

func (d *ozonTelegramDesk) save(in telegramSettingsInput) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	in.ChatID = strings.TrimSpace(in.ChatID)
	in.Token = strings.TrimSpace(in.Token)
	var chatID int64
	if in.ChatID != "" {
		var err error
		chatID, err = strconv.ParseInt(in.ChatID, 10, 64)
		if err != nil || chatID == 0 {
			return errors.New("введите числовой ID чата Telegram")
		}
	}
	if in.Enabled && (chatID == 0 || (in.ShopID == "" && in.AdsID == "")) {
		return errors.New("укажите ID чата и выберите хотя бы один кабинет для уведомлений")
	}
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, source := range []struct {
		id   string
		kind desktopconfig.ConnKind
	}{{in.ShopID, desktopconfig.ConnOzon}, {in.AdsID, desktopconfig.ConnOzonAds}} {
		if source.id == "" || !in.Enabled {
			continue
		}
		conn, ok := f.cfg.Connection(source.id)
		if !ok || !conn.Enabled || conn.Kind != source.kind {
			return errors.New("выберите включённый кабинет Ozon для уведомлений")
		}
	}
	undo, err := d.stageToken(in.Token, in.Enabled)
	if err != nil {
		return err
	}
	next := f.cfg
	cfg := &next.OzonTelegram
	if cfg.ChatID != chatID || cfg.ShopID != in.ShopID || cfg.AdsID != in.AdsID {
		cfg.LastSent, cfg.LastError = time.Time{}, ""
	}
	cfg.Enabled, cfg.ChatID, cfg.ShopID, cfg.AdsID = in.Enabled, chatID, in.ShopID, in.AdsID
	if err := f.saveConfigLocked(next); err != nil {
		return errors.Join(errors.New("настройки Telegram не удалось сохранить"), undo())
	}
	d.checkStatus = ""
	return nil
}

func (d *ozonTelegramDesk) stageToken(token string, required bool) (func() error, error) {
	noop := func() error { return nil }
	if token == "" && !required {
		return noop, nil
	}
	if token != "" && !telegram.ValidToken(token) {
		return nil, errors.New("проверьте формат токена бота Telegram")
	}
	store := d.settings.tokens
	old, err := store.Get(ozonTelegramAccount)
	exists := err == nil
	if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return nil, errors.New(keychainNote)
	}
	if token == "" {
		if !exists || old == "" {
			return nil, errors.New("укажите токен бота Telegram")
		}
		return noop, nil
	}
	if err := store.Set(ozonTelegramAccount, token); err != nil {
		return nil, errors.New("токен Telegram не удалось сохранить в хранилище ключей")
	}
	return func() error {
		var err error
		if exists {
			err = store.Set(ozonTelegramAccount, old)
		} else {
			err = store.Delete(ozonTelegramAccount)
		}
		if err != nil {
			return errors.New("предыдущий токен Telegram не удалось восстановить в хранилище ключей")
		}
		return nil
	}, nil
}

func (d *ozonTelegramDesk) token() (string, error) {
	token, err := d.settings.tokens.Get(ozonTelegramAccount)
	switch {
	case errors.Is(err, keychain.ErrNotFound), err == nil && token == "":
		return "", errors.New("сохраните токен бота Telegram")
	case err != nil:
		return "", errors.New(keychainNote)
	default:
		return token, nil
	}
}

func (d *ozonTelegramDesk) test(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.config()
	if cfg.ChatID == 0 {
		return errors.New("сначала сохраните ID чата Telegram")
	}
	token, err := d.token()
	if err != nil {
		return err
	}
	return d.send(ctx, token, cfg.ChatID, ozonTelegramTest)
}

func (d *ozonTelegramDesk) run(ctx context.Context, ticks <-chan time.Time) {
	d.check(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
			d.check(ctx)
		}
	}
}

func (d *ozonTelegramDesk) check(ctx context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.config()
	if ctx.Err() != nil || !cfg.Enabled || cfg.ChatID == 0 {
		return
	}

	now := d.now()
	report := d.evaluate(now, cfg.ShopID, cfg.AdsID)
	if (cfg.ShopID == "" || report.Shop != markets.AttentionReady) &&
		(cfg.AdsID == "" || report.Ads != markets.AttentionReady) {
		d.checkStatus = "Для проверки нужны свежие завершённые отчёты выбранных кабинетов."
		return
	}

	prefix := fmt.Sprintf("%x:", sha256.Sum256([]byte(strconv.FormatInt(cfg.ChatID, 10))))
	seen := make(map[string]bool)
	for key, until := range cfg.Seen {
		if signal, ok := strings.CutPrefix(key, prefix); ok && until.After(now) {
			seen[signal] = true
		}
	}
	batch := markets.PlanAttentionNotification(report.AttentionResult, cfg.ShopID, cfg.AdsID, seen)
	if len(batch.Keys) == 0 {
		d.checkStatus = "Новых сигналов в проверенных отчётах нет."
		return
	}
	token, err := d.token()
	if err != nil {
		d.checkStatus = err.Error()
		return
	}
	if ctx.Err() != nil {
		return
	}

	// ponytail: persist the attempt before the network call. An interrupted
	// request can have reached Telegram, so retrying it could send twice.
	// A durable outbox can add retries for outcomes known to be rejected.
	pending := make(map[string]time.Time, len(cfg.Seen)+len(batch.Keys))
	maps.Copy(pending, cfg.Seen)
	maps.DeleteFunc(pending, func(_ string, until time.Time) bool { return !until.After(now) })
	for _, key := range batch.Keys {
		pending[prefix+key] = now.Add(ozonTelegramKeep)
	}
	cfg.Seen, cfg.LastError = pending, ozonTelegramUnconfirmed
	if err := d.writeDelivery(cfg); err != nil {
		d.checkStatus = "Не удалось записать журнал уведомлений. Проверьте доступ к настройкам DVK."
		return
	}
	d.checkStatus = ""
	message := fmt.Sprintf("DVK · Ozon — новые сигналы\nРасход CPC без заказов: %d\nМало остатков: %d\nПодробности в DVK → Маркеты → Внимание.",
		batch.Ads, batch.Shop)
	if err := d.send(ctx, token, cfg.ChatID, message); err != nil {
		d.checkStatus = err.Error()
		return
	}
	cfg.LastSent, cfg.LastError = now, ""
	if err := d.writeDelivery(cfg); err != nil {
		d.checkStatus = "Telegram принял сообщение. Статус доставки не удалось сохранить в DVK."
	}
}

func (d *ozonTelegramDesk) writeDelivery(cfg desktopconfig.OzonTelegram) error {
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.cfg
	next.OzonTelegram = cfg
	return f.saveConfigLocked(next)
}
