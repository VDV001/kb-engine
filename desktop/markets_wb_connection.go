package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/wildberries"
)

// Allow for a previous request's per-account rate gate.
const wbCheckTimeout = 2 * time.Minute

func (a *App) AddWildberriesConnection(name, key string) (connRow, error) {
	ctx, cancel := context.WithTimeout(a.ctx, wbCheckTimeout)
	defer cancel()
	return a.settings.addWildberries(ctx, liveEndpoints(), name, key)
}

func (f *folderSettings) addWildberries(ctx context.Context, ep checkEndpoints, name, key string) (connRow, error) {
	f.wbSaveMu.Lock()
	defer f.wbSaveMu.Unlock()
	name, key = strings.TrimSpace(name), strings.TrimSpace(key)
	if key == "" {
		return connRow{}, errors.New("Укажите токен Wildberries с категорией «Аналитика» и доступом только на чтение")
	}
	if name == "" {
		name = "Wildberries"
	}
	c := desktopconfig.Connection{ID: "wb-" + randomString()[:8], Kind: desktopconfig.ConnWildberries, Name: name, Enabled: true}
	if err := desktopconfig.CheckConnections([]desktopconfig.Connection{c}); err != nil {
		return connRow{}, err
	}
	for _, existing := range f.snapshot().cfg.Connections {
		if existing.Kind == desktopconfig.ConnWildberries {
			old, _ := f.tokens.Get(connKeyAccount(existing.ID))
			if old == key {
				return connRow{}, errors.New("Такой токен Wildberries уже сохранен")
			}
		}
	}
	client, result := f.checkWBDraft(ctx, ep, key, true)
	if !result.OK {
		return connRow{}, errors.New(result.Note)
	}
	account := connKeyAccount(c.ID)
	if err := f.tokens.Set(account, key); err != nil {
		return connRow{}, errors.New("Не удалось сохранить токен Wildberries в Связке ключей")
	}
	if err := f.updateConfig(func(cfg *desktopconfig.Config) {
		cfg.Connections = append(cfg.Connections, c)
	}); err != nil {
		return connRow{}, errors.Join(err, f.tokens.Delete(account))
	}
	f.rememberWBClient(c.ID, client)
	return f.wildberriesConn(c), nil
}

func (f *folderSettings) wildberriesConn(c desktopconfig.Connection) connRow {
	row := connRow{ID: c.ID, Kind: string(c.Kind), Name: c.Name, Detail: "Wildberries API, только чтение",
		UsedBy: []string{"Маркеты → Wildberries"}, Section: "conn", Own: true, Enabled: c.Enabled}
	if !c.Enabled {
		row.Status = "выключено"
		return row
	}
	_, problem := f.connKey(c)
	row.Status, row.OK = problem, problem == ""
	if row.OK {
		row.Status = "токен в Связке ключей"
	}
	return row
}

func checkWildberries(ctx context.Context, client *wildberries.Client) connCheck {
	// Check yesterday in Moscow, the completed day closest to the present.
	now := time.Now().In(time.FixedZone("MSK", 3*60*60))
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if err := client.ProbeOrders(ctx, today.AddDate(0, 0, -1), today.Add(-time.Second)); err != nil {
		return failed(wbConnectionError(err))
	}
	return checked("Токен принят · категория «Аналитика» доступна")
}

func wbConnectionError(err error) string {
	switch {
	case errors.Is(err, wildberries.ErrUnauthorized):
		return "Токен не принят Wildberries — проверьте срок действия и категорию «Аналитика»"
	case errors.Is(err, wildberries.ErrOrderFeedBase):
		return "Базовый токен дает один запрос ленты заказов раз в 3 часа. Для загрузки заказов подключите персональный токен «Аналитика» с доступом только на чтение. Базовый токен можно использовать в «Прогнозе»."
	case errors.Is(err, wildberries.ErrFunnelBaseRate):
		return "Базовый токен допускает запрос воронки раз в 30 минут. Попробуйте позже или используйте персональный токен категории «Аналитика»."
	case errors.Is(err, wildberries.ErrFunnelBaseLimit):
		return "Для полного прогноза по 1000 и более товарам используйте персональный токен категории «Аналитика»: базовый токен допускает запрос раз в 30 минут. Отчет не загружен."
	case errors.Is(err, wildberries.ErrServiceToken), errors.Is(err, wildberries.ErrSellerToken):
		return "Используйте персональный токен категории «Аналитика»"
	case errors.Is(err, wildberries.ErrTooManyPages):
		return "Отчет превышает лимит страниц загрузки. Полный отчет не получен."
	case errors.Is(err, wildberries.ErrRateLimited):
		return "Wildberries ограничил частоту запросов — попробуйте позже"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "Проверка Wildberries не завершилась вовремя — попробуйте позже"
	case errors.Is(err, wildberries.ErrPeriod):
		return "Wildberries не принял период проверки"
	default:
		return "Не удалось получить отчет Wildberries — проверьте доступ и попробуйте позже"
	}
}

// Draft clients stay in memory only. Keep the per-token rate gate beyond the
// verification TTL so switching tokens cannot bypass the provider's limit.
const wbDraftTTL = time.Minute
const wbDraftRetention = 2 * time.Minute

type wbDraftKey struct {
	token     [sha256.Size]byte
	endpoints checkEndpoints
}

type wbDraftProbe struct {
	client            *wildberries.Client
	mu                sync.Mutex
	active            int
	checkedAt, usedAt time.Time
}

func (f *folderSettings) probeWBDraft(ctx context.Context, ep checkEndpoints, key string) (*wildberries.Client, connCheck) {
	return f.checkWBDraft(ctx, ep, key, false)
}

func (f *folderSettings) checkWBDraft(ctx context.Context, ep checkEndpoints, key string, reuse bool) (*wildberries.Client, connCheck) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, failed("Укажите токен Wildberries")
	}
	f.wbDraftMu.Lock()
	if f.wbDrafts == nil {
		f.wbDrafts = make(map[wbDraftKey]*wbDraftProbe)
	}
	id := wbDraftKey{sha256.Sum256([]byte(key)), ep}
	draft := f.wbDrafts[id]
	if draft == nil {
		draft = &wbDraftProbe{client: &wildberries.Client{Token: key, HTTP: ep.HTTP, AnalyticsURL: ep.WBAnalytics, FinanceURL: ep.WBFinance, FinanceControlsURL: ep.WBFinanceControls}}
		f.wbDrafts[id] = draft
	}
	draft.active++
	f.wbDraftMu.Unlock()
	defer func() {
		f.wbDraftMu.Lock()
		draft.active--
		draft.usedAt = time.Now()
		f.wbDraftMu.Unlock()
		time.AfterFunc(wbDraftRetention, func() {
			f.wbDraftMu.Lock()
			defer f.wbDraftMu.Unlock()
			if current := f.wbDrafts[id]; current == draft && current.active == 0 && time.Since(current.usedAt) >= wbDraftRetention {
				delete(f.wbDrafts, id)
			}
		})
	}()
	draft.mu.Lock()
	defer draft.mu.Unlock()
	if ctx.Err() != nil {
		return nil, failed("Проверка Wildberries отменена")
	}
	if reuse && time.Since(draft.checkedAt) < wbDraftTTL {
		return draft.client, checked("Токен принят · категория «Аналитика» доступна")
	}
	draft.checkedAt = time.Time{}
	result := checkWildberries(ctx, draft.client)
	if result.OK {
		draft.checkedAt = time.Now()
	}
	return draft.client, result
}
