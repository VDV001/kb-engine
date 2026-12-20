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
	_ "time/tzdata" // Supply IANA zones on desktop systems without zoneinfo.

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/telegram"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

const (
	// Keep the original account so configured bots work without re-entering the token.
	ozonTelegramAccount   = "ozon-attention-telegram-bot"
	ozonTelegramEvery     = 15 * time.Minute
	ozonTelegramDailyTick = time.Minute
	// Alert windows age out of EvaluateAttention after 48 hours.
	ozonTelegramKeep        = 96 * time.Hour
	ozonTelegramTest        = "DVK · тестовое уведомление. Бот может отправлять сообщения в этот чат."
	ozonTelegramUnconfirmed = "Доставка не подтверждена. DVK не повторяет попытку для этих сигналов."
)

type telegramSettingsInput struct {
	Enabled             bool   `json:"enabled"`
	ShopID              string `json:"shopId"`
	AdsID               string `json:"adsId"`
	ChatID              string `json:"chatId"`
	Token               string `json:"token"`
	DailyTime           string `json:"dailyTime"`
	TimeZone            string `json:"timeZone"`
	LinkServerID        string `json:"linkServerId"`
	DestinationRevision uint64 `json:"destinationRevision"`
}

type telegramSettingsView struct {
	Enabled             bool                 `json:"enabled"`
	ShopID              string               `json:"shopId"`
	AdsID               string               `json:"adsId"`
	ChatID              string               `json:"chatId"`
	DailyTime           string               `json:"dailyTime"`
	TimeZone            string               `json:"timeZone"`
	LastSent            string               `json:"lastSent"`
	LastError           string               `json:"lastError"`
	CheckStatus         string               `json:"checkStatus"`
	LinkServerID        string               `json:"linkServerId"`
	LinkServers         []telegramLinkServer `json:"linkServers"`
	DestinationRevision uint64               `json:"destinationRevision"`
}

type ozonTelegramDesk struct {
	settings     *folderSettings
	send         func(context.Context, string, int64, string) error
	sendWithLink func(context.Context, string, int64, string, string, string) error
	evaluate     func(time.Time, string, string) attentionView
	problems     func() problemsView
	now          func() time.Time

	mu             sync.Mutex // настройки, тест и фоновая отправка последовательно
	checkStatus    string
	problemsStatus string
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
	current := d.settings.snapshot().cfg
	cfg := current.OzonTelegram
	cfg.ChatID = current.TelegramDestination().ChatID
	return cfg
}

func (d *ozonTelegramDesk) view() telegramSettingsView {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.settings.snapshot().cfg
	cfg := current.OzonTelegram
	out := telegramSettingsView{Enabled: cfg.Enabled, ShopID: cfg.ShopID, AdsID: cfg.AdsID,
		DailyTime: cfg.DailyTime, TimeZone: cfg.TimeZone, LinkServerID: cfg.LinkServerID,
		LinkServers: linkServers(current), LastError: cfg.LastError, CheckStatus: d.checkStatus}
	out.DestinationRevision = current.TelegramDestination().Revision
	if chat := current.TelegramDestination().ChatID; chat != 0 {
		out.ChatID = strconv.FormatInt(chat, 10)
	}
	if !cfg.LastSent.IsZero() {
		out.LastSent = cfg.LastSent.Format(time.RFC3339)
	}
	return out
}

func (d *ozonTelegramDesk) save(in telegramSettingsInput) error {
	return d.saveSubscription(in, false)
}

// MarketsOzonSubscriptionSave changes only the Ozon subscription.
func (a *App) MarketsOzonSubscriptionSave(in telegramSettingsInput) error {
	return a.ozonTelegram.saveSubscription(in, true)
}

func (d *ozonTelegramDesk) saveSubscription(in telegramSettingsInput, subscriptionOnly bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if subscriptionOnly {
		if in.DestinationRevision != d.settings.snapshot().cfg.TelegramDestination().Revision {
			return errors.New("подключение Telegram изменилось — обновите настройки подписки")
		}
		in.ChatID = strconv.FormatInt(d.config().ChatID, 10)
		if in.ChatID == "0" {
			in.ChatID = ""
		}
		in.Token = ""
	}
	in.ChatID = strings.TrimSpace(in.ChatID)
	in.Token = strings.TrimSpace(in.Token)
	in.DailyTime = strings.TrimSpace(in.DailyTime)
	in.TimeZone = strings.TrimSpace(in.TimeZone)
	if _, err := ozonDailySchedule(in.DailyTime, in.TimeZone); err != nil {
		return err
	}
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
	if in.LinkServerID != "" && ozonSummaryOrigin(f.cfg, in.LinkServerID) == nil {
		return errors.New("выберите включённый kb-сервер с адресом HTTPS для ссылок из Telegram")
	}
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
	undo, tokenChanged, err := d.stageToken(in.Token, in.Enabled)
	if err != nil {
		return err
	}
	next := f.cfg
	cfg := &next.OzonTelegram
	destination := next.TelegramDestination()
	if destination.ChatID != chatID || tokenChanged {
		resetTelegramDelivery(cfg)
		destination = desktopconfig.TelegramConnection{ChatID: chatID, Revision: destination.Revision + 1}
		next.ProblemsTelegram.ResetDestination(destination.Revision)
		d.problemsStatus = ""
	}
	next.Telegram = &destination
	if cfg.ChatID != chatID || cfg.ShopID != in.ShopID || cfg.AdsID != in.AdsID {
		cfg.LastSent, cfg.LastError = time.Time{}, ""
	}
	if cfg.ChatID != chatID || cfg.LinkServerID != in.LinkServerID {
		cfg.Summaries = nil
	}
	cfg.LinkServerID = in.LinkServerID
	clearDeliveryPause(cfg)
	cfg.Enabled, cfg.ChatID, cfg.ShopID, cfg.AdsID = in.Enabled, chatID, in.ShopID, in.AdsID
	cfg.DailyTime, cfg.TimeZone = in.DailyTime, in.TimeZone
	if err := f.saveConfigLocked(next); err != nil {
		return errors.Join(errors.New("настройки Telegram не удалось сохранить"), undo())
	}
	d.checkStatus = ""
	return nil
}

func ozonDailySchedule(wallTime, timeZone string) (*domain.DailySchedule, error) {
	if wallTime == "" && timeZone == "" {
		return nil, nil
	}
	if timeZone == "" || timeZone == "Local" {
		return nil, domain.ErrDailySchedule
	}
	zone, err := time.LoadLocation(timeZone)
	if err != nil {
		return nil, domain.ErrDailySchedule
	}
	return domain.NewDailySchedule(wallTime, zone)
}

func (d *ozonTelegramDesk) stageToken(token string, required bool) (func() error, bool, error) {
	noop := func() error { return nil }
	if token == "" && !required {
		return noop, false, nil
	}
	if token != "" && !telegram.ValidToken(token) {
		return nil, false, errors.New("проверьте формат токена бота Telegram")
	}
	store := d.settings.tokens
	old, err := store.Get(ozonTelegramAccount)
	exists := err == nil
	if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return nil, false, errors.New(keychainNote)
	}
	if token == "" {
		if !exists || old == "" {
			return nil, false, errors.New("укажите токен бота Telegram")
		}
		return noop, false, nil
	}
	if exists && old == token {
		return noop, false, nil
	}
	if err := store.Set(ozonTelegramAccount, token); err != nil {
		return nil, false, errors.New("токен Telegram не удалось сохранить в хранилище ключей")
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
	}, true, nil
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
	destination := d.settings.snapshot().cfg.TelegramDestination()
	var err error
	if cfg.ChatID == 0 {
		err = errors.New("сначала сохраните ID чата Telegram")
	} else {
		var token string
		token, err = d.token()
		if err == nil {
			err = d.send(ctx, token, cfg.ChatID, ozonTelegramTest)
		}
	}
	destination.TestStatus, destination.TestError = "", ""
	if err != nil {
		destination.TestError = err.Error()
	} else {
		destination.TestStatus = "Telegram принял тестовое сообщение."
		if clearDeliveryPause(&cfg) {
			d.checkStatus = ""
		}
	}
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.cfg
	next.Telegram, next.OzonTelegram = &destination, cfg
	if saveErr := f.saveConfigLocked(next); saveErr != nil {
		return errors.Join(err, errors.New("статус проверки Telegram не удалось сохранить в DVK"))
	}
	return err
}

func clearDeliveryPause(cfg *desktopconfig.OzonTelegram) bool {
	if !cfg.AwaitingDeliveryCheck {
		return false
	}
	cfg.AwaitingDeliveryCheck, cfg.LastError = false, ""
	return true
}

func (d *ozonTelegramDesk) run(ctx context.Context, ticks <-chan time.Time) {
	nextInstant := d.now().Add(ozonTelegramEvery)
	d.check(ctx)
	d.checkProblems(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
			now := d.now()
			instantDue := !now.Before(nextInstant)
			if instantDue {
				nextInstant = now.Add(ozonTelegramEvery)
				d.checkProblems(ctx)
			}
			if cfg := d.config(); instantDue || cfg.DailyTime != "" || cfg.TimeZone != "" {
				d.check(ctx)
			}
		}
	}
}

func (d *ozonTelegramDesk) check(ctx context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.checkLocked(ctx, false)
}

// MarketsOzonTelegramSendNow sends one summary of new signals to the saved chat.
// It never enables automatic dispatch or changes its schedule.
func (a *App) MarketsOzonTelegramSendNow(revision uint64) error {
	d := a.ozonTelegram
	d.mu.Lock()
	defer d.mu.Unlock()
	if revision != d.settings.snapshot().cfg.TelegramDestination().Revision {
		return errors.New("подключение Telegram изменилось — обновите настройки подписки")
	}
	if d.checkLocked(a.ctx, true) {
		return nil
	}
	if d.checkStatus != "" {
		return errors.New(d.checkStatus)
	}
	return errors.New("сводка не отправлена — проверьте настройки Telegram")
}

func (d *ozonTelegramDesk) checkLocked(ctx context.Context, manual bool) bool {
	cfg := d.config()
	if !d.deliveryAllowed(ctx, cfg, manual) {
		return false
	}

	now := d.now()
	prefix := fmt.Sprintf("%x:", sha256.Sum256([]byte(strconv.FormatInt(cfg.ChatID, 10))))
	dailyKey := ""
	if !manual {
		var status string
		dailyKey, status = dailySummarySlot(cfg, prefix, now)
		if status != "" {
			d.checkStatus = status
			return false
		}
	}
	batch, ok := d.planNotification(cfg, now, prefix, manual)
	if !ok {
		return false
	}
	token, err := d.token()
	if err != nil {
		d.checkStatus = err.Error()
		return false
	}
	if ctx.Err() != nil {
		return false
	}

	return d.sendNotification(ctx, cfg, batch, token, prefix, dailyKey, now)
}

func (d *ozonTelegramDesk) deliveryAllowed(ctx context.Context, cfg desktopconfig.OzonTelegram, manual bool) bool {
	if ctx.Err() != nil || (!cfg.Enabled && !manual) || cfg.ChatID == 0 || cfg.AwaitingDeliveryCheck {
		if manual {
			d.checkStatus = "Проверьте подключение и статус доставки Telegram."
		}
		return false
	}

	if manual && cfg.LinkServerID == "" {
		d.checkStatus = "Выберите сервер для ссылки на сводку и сохраните настройки."
		return false
	}

	return true
}

func (d *ozonTelegramDesk) planNotification(cfg desktopconfig.OzonTelegram, now time.Time, prefix string, manual bool) (markets.AttentionNotification, bool) {
	report := d.evaluate(now, cfg.ShopID, cfg.AdsID)
	if (cfg.ShopID == "" || report.Shop != markets.AttentionReady) &&
		(cfg.AdsID == "" || report.Ads != markets.AttentionReady) {
		d.checkStatus = "Для проверки нужны свежие завершённые отчёты выбранных кабинетов."
		return markets.AttentionNotification{}, false
	}

	seen := make(map[string]bool)
	for key, until := range cfg.Seen {
		if signal, ok := strings.CutPrefix(key, prefix); ok && until.After(now) {
			seen[signal] = true
		}
	}
	batch := markets.PlanAttentionNotification(report.AttentionResult, cfg.ShopID, cfg.AdsID, seen)
	if len(batch.Keys) == 0 && !manual {
		d.checkStatus = "Новых сигналов в проверенных отчётах нет."
		return markets.AttentionNotification{}, false
	}
	return batch, true
}

func (d *ozonTelegramDesk) sendNotification(ctx context.Context, cfg desktopconfig.OzonTelegram, batch markets.AttentionNotification, token, prefix, dailyKey string, now time.Time) bool {
	// ponytail: the journal preserves dedupe across restarts, including interrupted
	// requests. The transport only retries an explicit 429 within its wait budget.
	// A durable outbox would be needed to resume that wait after restarting DVK.
	previous := cfg
	link := ""
	if cfg.LinkServerID != "" && len(batch.Keys) > 0 {
		origin := ozonSummaryOrigin(d.settings.snapshot().cfg, cfg.LinkServerID)
		if origin == nil || d.sendWithLink == nil {
			d.checkStatus = "Сервер для ссылки на сводку недоступен. Проверьте настройки Telegram."
			return false
		}
		origin.Path = "/m/ozon-summary.html"
		origin.Fragment = stageOzonTelegramSummary(&cfg, batch, now)
		link = origin.String()
	}
	pending := make(map[string]time.Time, len(previous.Seen)+len(batch.Keys))
	maps.Copy(pending, previous.Seen)
	maps.DeleteFunc(pending, func(_ string, until time.Time) bool { return !until.After(now) })
	for _, key := range batch.Keys {
		pending[prefix+key] = now.Add(ozonTelegramKeep)
	}
	if dailyKey != "" {
		pending[dailyKey] = now.Add(ozonTelegramKeep)
	}
	cfg.Seen, cfg.LastError = pending, ozonTelegramUnconfirmed
	if err := d.writeDelivery(cfg); err != nil {
		d.checkStatus = "Не удалось записать журнал уведомлений. Проверьте доступ к настройкам DVK."
		return false
	}
	d.checkStatus = ""
	title := "DVK · Ozon — новые сигналы"
	if dailyKey != "" {
		title = "DVK · Ozon — Дневная сводка"
	}
	message := fmt.Sprintf("%s\nРасход CPC без заказов: %d\nМало остатков: %d\nПодробности в DVK → Маркеты → Ozon → Что проверить сегодня.",
		title, batch.Ads, batch.Shop)
	if len(batch.Keys) == 0 {
		message = "DVK · Ozon — разовая проверка\nНовых сигналов в проверенных отчётах нет. Уже отправленные сигналы повторно не включены."
	}
	var sendErr error
	if link == "" {
		sendErr = d.send(ctx, token, cfg.ChatID, message)
	} else {
		sendErr = d.sendWithLink(ctx, token, cfg.ChatID, message, "Открыть в DVK", link)
	}
	d.finishDelivery(cfg, previous, sendErr)
	return sendErr == nil
}

// finishDelivery commits the outcome while check still holds the delivery lock.
func (d *ozonTelegramDesk) finishDelivery(cfg, previous desktopconfig.OzonTelegram, err error) {
	if err != nil {
		// The client only exposes context cancellation when the request was not dispatched.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			cfg.Seen, cfg.Summaries, cfg.LastError = previous.Seen, previous.Summaries, ""
			if err := d.writeDelivery(cfg); err != nil {
				d.checkStatus = "Не удалось снять отметку об отменённой отправке."
			}
			return
		}
		if rejection, rejected := errors.AsType[telegram.Rejection](err); rejected {
			cfg.Seen, cfg.Summaries = previous.Seen, previous.Summaries
			cfg.AwaitingDeliveryCheck = true
			cfg.LastError = rejection.Error() + ". Автоотправка приостановлена. После исправления отправьте тест или сохраните настройки снова."
			if err := d.writeDelivery(cfg); err != nil {
				d.checkStatus = "Telegram отклонил сообщение. Статус отказа не удалось сохранить в DVK."
			}
			return
		}
		d.checkStatus = err.Error()
		return
	}
	cfg.LastSent, cfg.LastError = d.now(), ""
	if err := d.writeDelivery(cfg); err != nil {
		d.checkStatus = "Telegram принял сообщение. Статус доставки не удалось сохранить в DVK."
	}
}

func dailySummarySlot(cfg desktopconfig.OzonTelegram, prefix string, now time.Time) (key, status string) {
	schedule, err := ozonDailySchedule(cfg.DailyTime, cfg.TimeZone)
	if err != nil {
		return "", err.Error()
	}
	if schedule == nil {
		return "", ""
	}
	day := schedule.DueDay(now)
	if day == "" {
		return "", "Ожидаю время дневной сводки."
	}
	key = prefix + "daily:" + day
	if cfg.Seen[key].After(now) {
		return "", "Сегодняшняя сводка уже обработана."
	}
	return key, ""
}

func (d *ozonTelegramDesk) writeDelivery(cfg desktopconfig.OzonTelegram) error {
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.cfg
	next.OzonTelegram = cfg
	return f.saveConfigLocked(next)
}
