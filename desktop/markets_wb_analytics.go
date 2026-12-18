package main

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/wildberries"
)

// These DTOs keep identifiers exact across the Wails/JavaScript boundary.
type wbStockRow struct {
	NmID            string `json:"nmId"`
	ChrtID          string `json:"chrtId"`
	WarehouseID     string `json:"warehouseId"`
	WarehouseName   string `json:"warehouseName"`
	RegionName      string `json:"regionName"`
	Quantity        *int64 `json:"quantity"`
	InWayToClient   *int64 `json:"inWayToClient"`
	InWayFromClient *int64 `json:"inWayFromClient"`
}
type wbStockReport struct {
	LoadedAt string       `json:"loadedAt"`
	Rows     []wbStockRow `json:"rows"`
}

type wbStockSource struct {
	Report  *wbStockReport `json:"report"`
	Warning string         `json:"warning"`
}

type wbStocksView struct {
	Account string        `json:"account"`
	FBW     wbStockSource `json:"fbw"`
	FBS     wbStockSource `json:"fbs"`
}

func wbStockResult(report wildberries.StockReport, err error, seller bool) wbStockSource {
	if err != nil {
		message := wbConnectionError(err)
		if errors.Is(err, wildberries.ErrSellerToken) || (seller && errors.Is(err, wildberries.ErrUnauthorized)) {
			message = "Для остатков требуется персональный токен категории «Аналитика»"
		}
		return wbStockSource{Warning: message}
	}
	rows := make([]wbStockRow, 0, len(report.Rows))
	for _, r := range report.Rows {
		rows = append(rows, wbStockRow{
			NmID: strconv.FormatInt(r.NmID, 10), ChrtID: strconv.FormatUint(r.ChrtID, 10), WarehouseID: strconv.FormatInt(r.WarehouseID, 10),
			WarehouseName: r.WarehouseName, RegionName: r.RegionName, Quantity: r.Quantity, InWayToClient: r.InWayToClient, InWayFromClient: r.InWayFromClient,
		})
	}
	return wbStockSource{Report: &wbStockReport{LoadedAt: report.LoadedAt, Rows: rows}}
}

// MarketsWBStocks retrieves two independent stock snapshots, without writing
// to the operational warehouse ledger or combining their quantities.
func (a *App) MarketsWBStocks(id string) (wbStocksView, error) {
	client, err := a.settings.wbCabinet(id, liveEndpoints())
	if err != nil {
		return wbStocksView{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	defer cancel()
	return wbStocksFromClient(ctx, client, id), nil
}

func wbStocksFromClient(ctx context.Context, client *wildberries.Client, id string) wbStocksView {
	view := wbStocksView{Account: id}
	var wg sync.WaitGroup
	wg.Go(func() {
		report, err := client.WBStocks(ctx)
		view.FBW = wbStockResult(report, err, false)
	})
	wg.Go(func() {
		report, err := client.SellerStocks(ctx)
		view.FBS = wbStockResult(report, err, true)
	})
	wg.Wait()
	return view
}

type wbForecastRow struct {
	NmID            string   `json:"nmId"`
	Article         string   `json:"article"`
	Title           string   `json:"title"`
	Orders          *int64   `json:"orders"`
	Buyouts         *int64   `json:"buyouts"`
	OrdersPerDay    *float64 `json:"ordersPerDay"`
	BuyoutsPerDay   *float64 `json:"buyoutsPerDay"`
	ForecastOrders  *float64 `json:"forecastOrders"`
	ForecastBuyouts *float64 `json:"forecastBuyouts"`
}

type wbForecastView struct {
	Account  string          `json:"account"`
	From     string          `json:"from"`
	To       string          `json:"to"`
	LoadedAt string          `json:"loadedAt"`
	Days     int             `json:"days"`
	Horizon  int             `json:"horizon"`
	Rows     []wbForecastRow `json:"rows"`
}

func wbRate(count *int64, days, horizon int) (*float64, *float64) {
	if count == nil {
		return nil, nil
	}
	rate := float64(*count) / float64(days)
	return new(rate), new(rate * float64(horizon))
}

func wbForecastRows(rows []wildberries.FunnelRow, days, horizon int) []wbForecastRow {
	out := make([]wbForecastRow, 0, len(rows))
	for _, row := range rows {
		stats := row.Statistic.Selected
		p := wbForecastRow{NmID: strconv.FormatInt(row.Product.NmID, 10), Article: row.Product.VendorCode, Title: row.Product.Title, Orders: stats.OrderCount, Buyouts: stats.BuyoutCount}
		p.OrdersPerDay, p.ForecastOrders = wbRate(p.Orders, days, horizon)
		p.BuyoutsPerDay, p.ForecastBuyouts = wbRate(p.Buyouts, days, horizon)
		out = append(out, p)
	}
	return out
}

// MarketsWBForecast extrapolates observed order-cohort counts over a selected
// horizon. ponytail: constant daily average; extend only with validated history.
func (a *App) MarketsWBForecast(id, from, to string, horizon int) (wbForecastView, error) {
	first, last, err := wbDates(from, to)
	if err != nil {
		return wbForecastView{}, err
	}
	now := time.Now().In(wbMSK)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, wbMSK)
	if horizon < 1 || horizon > 365 || first.Before(today.AddDate(0, 0, -365)) || !last.Before(today) {
		return wbForecastView{}, errors.New("Выберите прошедший период в пределах 365 дней и горизонт от 1 до 365 дней")
	}
	days := int(last.Sub(first)/(24*time.Hour)) + 1
	client, err := a.settings.wbCabinet(id, liveEndpoints())
	if err != nil {
		return wbForecastView{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	defer cancel()
	rows, err := client.Funnel(ctx, first, last)
	if err != nil {
		return wbForecastView{}, errors.New(wbConnectionError(err))
	}
	return wbForecastView{Account: id, From: from, To: to, LoadedAt: time.Now().Format(time.RFC3339), Days: days, Horizon: horizon, Rows: wbForecastRows(rows, days, horizon)}, nil
}
