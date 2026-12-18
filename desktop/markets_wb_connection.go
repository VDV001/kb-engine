package main

import (
	"context"
	"errors"
	"strings"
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
	client := &wildberries.Client{Token: key, HTTP: ep.HTTP, AnalyticsURL: ep.WBAnalytics, FinanceURL: ep.WBFinance, FinanceControlsURL: ep.WBFinanceControls}
	if result := checkWildberries(ctx, client); !result.OK {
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
