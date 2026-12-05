package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/yandexmarket"
)

func yandexCampaignID(value string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("Укажите числовой ID кампании магазина из настроек Яндекс Маркета")
	}
	return id, nil
}

func checkYandexMarket(ctx context.Context, account, key string) connCheck {
	id, err := yandexCampaignID(account)
	if err != nil {
		return failed(err.Error())
	}
	if _, err := yandexmarket.New(key).Campaign(ctx, id); err != nil {
		return failed(err.Error())
	}
	return checked("Ключ принят, магазин доступен")
}

func (a *App) AddYandexMarketConnection(name, campaignID, key string) (connRow, error) {
	id, err := yandexCampaignID(campaignID)
	if err != nil {
		return connRow{}, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return connRow{}, errors.New("Укажите API-ключ Яндекс Маркета с доступом на чтение")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	campaign, err := yandexmarket.New(key).Campaign(ctx, id)
	if err != nil {
		return connRow{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = campaign.Domain
	}
	if name == "" {
		name = fmt.Sprintf("Магазин %d", id)
	}
	c := desktopconfig.Connection{ID: "yandex-market-" + randomString()[:8], Kind: desktopconfig.ConnYandexMarket,
		Name: name, Account: strconv.FormatInt(id, 10), Enabled: true}
	if err := desktopconfig.CheckConnections([]desktopconfig.Connection{c}); err != nil {
		return connRow{}, err
	}
	f := a.settings
	account := connKeyAccount(c.ID)
	if err := f.tokens.Set(account, key); err != nil {
		return connRow{}, errors.New("Не удалось сохранить ключ Яндекс Маркета в системном хранилище")
	}
	if err := f.updateConfig(func(cfg *desktopconfig.Config) { cfg.Connections = append(cfg.Connections, c) }); err != nil {
		return connRow{}, errors.Join(err, f.tokens.Delete(account))
	}
	return f.yandexMarketConn(c), nil
}

func (f *folderSettings) yandexMarketConn(c desktopconfig.Connection) connRow {
	row := connRow{ID: c.ID, Kind: string(c.Kind), Name: c.Name, Detail: "Яндекс Маркет, магазин " + c.Account,
		UsedBy: []string{"Маркеты → Яндекс Маркет"}, Section: "conn", Own: true, Enabled: c.Enabled, Share: c.Share}
	if c.Share {
		row.UsedBy = append(row.UsedBy, "чат: сводка заказов и остатков")
	}
	switch {
	case !c.Enabled:
		row.Status = "выключено"
	default:
		_, problem := f.connKey(c)
		row.Status, row.OK = problem, problem == ""
		if row.OK {
			row.Status = "ключ в системном хранилище"
		}
	}
	return row
}

func (a *App) MarketsYandex(connection, from, to string) (yandexmarket.ShopView, error) {
	begin, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return yandexmarket.ShopView{}, errors.New("Укажите начало периода")
	}
	end, err := time.Parse(time.DateOnly, to)
	if err != nil || end.Before(begin) || end.Sub(begin) >= 30*24*time.Hour {
		return yandexmarket.ShopView{}, errors.New("Выберите период не больше 30 календарных дней")
	}
	f := a.settings
	c, ok := f.snapshot().cfg.Connection(connection)
	if !ok || c.Kind != desktopconfig.ConnYandexMarket || !c.Enabled {
		return yandexmarket.ShopView{}, errors.New("Выберите подключенный магазин Яндекс Маркета")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	return f.readYandexMarket(ctx, c, from, to)
}

func (f *folderSettings) readYandexMarket(ctx context.Context, c desktopconfig.Connection, from, to string) (yandexmarket.ShopView, error) {
	id, err := yandexCampaignID(c.Account)
	if err != nil {
		return yandexmarket.ShopView{}, err
	}
	key, problem := f.connKey(c)
	if problem != "" {
		return yandexmarket.ShopView{}, errors.New(problem)
	}
	return yandexmarket.New(key).Shop(ctx, id, from, to)
}
