package main

import (
	"cmp"
	"context"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/wildberries"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

var wbMSK = time.FixedZone("MSK", 3*60*60)

func wbDates(from, to string) (time.Time, time.Time, error) {
	first, e1 := time.ParseInLocation(time.DateOnly, from, wbMSK)
	last, e2 := time.ParseInLocation(time.DateOnly, to, wbMSK)
	if e1 != nil || e2 != nil || last.Before(first) {
		return time.Time{}, time.Time{}, errors.New("Выберите корректный период Wildberries")
	}
	return first, last.AddDate(0, 0, 1).Add(-time.Millisecond), nil
}

func (f *folderSettings) rememberWBClient(id string, client *wildberries.Client) {
	f.wbClientsMu.Lock()
	defer f.wbClientsMu.Unlock()
	if f.wbClients == nil {
		f.wbClients = make(map[string]*wildberries.Client)
	}
	f.wbClients[id] = client
}

func (f *folderSettings) dropWBClient(id string) {
	f.wbClientsMu.Lock()
	defer f.wbClientsMu.Unlock()
	delete(f.wbClients, id)
}

func (f *folderSettings) wbCabinet(id string, ep checkEndpoints) (*wildberries.Client, error) {
	c, ok := f.snapshot().cfg.Connection(id)
	if !ok || c.Kind != desktopconfig.ConnWildberries || !c.Enabled {
		return nil, errors.New("Выберите включенный кабинет Wildberries")
	}
	key, bad := f.connKey(c)
	if bad != "" {
		return nil, errors.New(bad)
	}
	f.wbClientsMu.Lock()
	defer f.wbClientsMu.Unlock()
	if current := f.wbClients[id]; current != nil && current.Token == key && current.AnalyticsURL == ep.WBAnalytics && current.FinanceURL == ep.WBFinance && current.FinanceControlsURL == ep.WBFinanceControls && current.HTTP == ep.HTTP {
		return current, nil
	}
	client := &wildberries.Client{Token: key, HTTP: ep.HTTP, AnalyticsURL: ep.WBAnalytics, FinanceURL: ep.WBFinance, FinanceControlsURL: ep.WBFinanceControls}
	if f.wbClients == nil {
		f.wbClients = make(map[string]*wildberries.Client)
	}
	f.wbClients[id] = client
	return client, nil
}

type wbOrderAmounts struct {
	Orders                        int    `json:"orders"`
	Buyouts                       int    `json:"buyouts"`
	Cancelled                     int    `json:"cancelled"`
	Returns                       int    `json:"returns"`
	Defective                     int    `json:"defective"`
	Unknown                       int    `json:"unknown"`
	OrderedValue                  string `json:"orderedValue"`
	BuyoutValue                   string `json:"buyoutValue"`
	ordered, buyout               big.Rat
	missingOrdered, missingBuyout bool
}

type wbOrderProduct struct {
	SKU     string `json:"sku"`
	Article string `json:"article"`
	wbOrderAmounts
}

type wbShopView struct {
	Account  string           `json:"account"`
	From     string           `json:"from"`
	To       string           `json:"to"`
	LoadedAt string           `json:"loadedAt"`
	Rows     []wbOrderProduct `json:"rows"`
	wbOrderAmounts
}

func (v *wbOrderAmounts) add(row wildberries.OrderRow) {
	v.Orders++
	switch row.Status {
	case "created":
	case "buyout":
		v.Buyouts++
	case "cancel":
		v.Cancelled++
	case "return":
		v.Returns++
	case "returnDefective":
		v.Defective++
	default:
		v.Unknown++
	}
	if row.SellerPrice == nil {
		v.missingOrdered = true
		if row.Status == "buyout" {
			v.missingBuyout = true
		}
		return
	}
	price, ok := new(big.Rat).SetString(row.SellerPrice.Decimal)
	if !ok {
		v.missingOrdered = true
		if row.Status == "buyout" {
			v.missingBuyout = true
		}
		return
	}
	v.ordered.Add(&v.ordered, price)
	if row.Status == "buyout" {
		v.buyout.Add(&v.buyout, price)
	}
}

func (v *wbOrderAmounts) finish() {
	if !v.missingOrdered {
		v.OrderedValue = v.ordered.FloatString(2)
	}
	if !v.missingBuyout {
		v.BuyoutValue = v.buyout.FloatString(2)
	}
}

func wbShopFromOrders(account, from, to string, report wildberries.OrderReport) (wbShopView, error) {
	if report.Currency != "RUB" {
		return wbShopView{}, errors.New("Отчет Wildberries содержит другую валюту. Суммы в рублях не рассчитаны")
	}
	view := wbShopView{Account: account, From: from, To: to, LoadedAt: report.SnapshotTime, Rows: []wbOrderProduct{}}
	products := make(map[int64]*wbOrderProduct)
	for _, row := range report.Rows {
		view.add(row)
		p := products[row.NmID]
		if p == nil {
			p = &wbOrderProduct{SKU: strconv.FormatInt(row.NmID, 10)}
			products[row.NmID] = p
		}
		p.add(row)
	}
	for _, p := range products {
		p.finish()
		view.Rows = append(view.Rows, *p)
	}
	slices.SortFunc(view.Rows, func(a, b wbOrderProduct) int { return cmp.Compare(a.SKU, b.SKU) })
	view.finish()
	return view, nil
}

// MarketsWBLoad displays operational order states, with the period interpreted
// by current status date, never as the financial revenue or a stock movement.
func (a *App) MarketsWBLoad(id, from, to string) (wbShopView, error) {
	first, last, err := wbDates(from, to)
	if err != nil {
		return wbShopView{}, err
	}
	now := time.Now().In(wbMSK)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, wbMSK)
	if first.Before(day.AddDate(0, 0, -30)) || !last.Before(day.AddDate(0, 0, 1)) {
		return wbShopView{}, errors.New("Лента заказов Wildberries доступна за последние 31 день")
	}
	client, err := a.settings.wbCabinet(id, liveEndpoints())
	if err != nil {
		return wbShopView{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	defer cancel()
	report, err := client.Orders(ctx, first, last)
	if err != nil {
		return wbShopView{}, errors.New(wbConnectionError(err))
	}
	return wbShopFromOrders(id, from, to, report)
}

func wbString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
func wbNumber(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

func wbFinanceInputs(report wildberries.FinanceReport) ([]usecase.WBFinanceInput, error) {
	rows := make([]usecase.WBFinanceInput, 0, len(report.Rows))
	for _, r := range report.Rows {
		if r.Currency == nil || *r.Currency != "RUB" {
			return nil, errors.New("Финансовый отчет Wildberries не содержит подтвержденную валюту RUB")
		}
		row := usecase.WBFinanceInput{ReportID: wbNumber(r.ReportID), RowID: strconv.FormatInt(r.RRDID, 10), SKU: wbNumber(r.NmID), Article: wbString(r.VendorCode), SRID: wbString(r.SRID), DocType: wbString(r.DocTypeName), Kind: wbString(r.SellerOperName), OrderDate: wbString(r.OrderDt), SaleDate: wbString(r.SaleDt), AccrualDate: wbString(r.RRDate), Fields: make(map[string]string)}
		if r.NmID != nil && *r.NmID == 0 {
			row.SKU = ""
		}
		if r.Quantity != nil {
			row.Quantity = *r.Quantity
		}
		for key, value := range map[string]*wildberries.Amount{
			"retailAmount": r.RetailAmount, "retailPriceWithDisc": r.RetailPriceWithDisc, "ppvzSalesCommission": r.PPVZSalesCommission,
			"forPay": r.ForPay, "vw": r.VW, "vwNds": r.VWNDS, "acquiringFee": r.AcquiringFee,
			"deliveryService": r.DeliveryService, "penalty": r.Penalty, "additionalPayment": r.AdditionalPayment,
			"rebillLogisticCost": r.RebillLogisticCost, "paidStorage": r.PaidStorage, "deduction": r.Deduction, "paidAcceptance": r.PaidAcceptance,
			"installmentCofinancingAmount": r.InstallmentCofinancingAmount, "cashbackAmount": r.CashbackAmount,
			"cashbackDiscount": r.CashbackDiscount, "cashbackCommissionChange": r.CashbackCommissionChange,
			"paymentSchedule": r.PaymentSchedule,
		} {
			if value != nil {
				row.Fields[key] = value.Decimal
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func wbFinanceControls(report wildberries.FinanceControlReport) ([]usecase.WBFinanceControl, error) {
	rows := make([]usecase.WBFinanceControl, 0, len(report.Rows))
	for _, row := range report.Rows {
		if row.Currency != "RUB" || row.ForPaySum == nil || row.BankPaymentSum == nil || row.RetailAmountSum == nil {
			return nil, errors.New("Wildberries не предоставил все контрольные суммы в рублях")
		}
		rows = append(rows, usecase.WBFinanceControl{ReportID: strconv.FormatInt(row.ReportID, 10), ForPay: row.ForPaySum.Decimal, BankPayment: row.BankPaymentSum.Decimal, Revenue: row.RetailAmountSum.Decimal})
	}
	return rows, nil
}

// MarketsWBFinance reads the last verified statement, or loads a full weekly
// report and reconciles it against the independent WB summary before saving.
func (a *App) MarketsWBFinance(id, from, to string, refresh bool) (usecase.WBStatement, error) {
	first, last, err := wbDates(from, to)
	if err != nil {
		return usecase.WBStatement{}, err
	}
	if a.marketLedger == nil {
		return usecase.WBStatement{}, errors.New("Финансовый журнал недоступен")
	}
	if a.settings == nil {
		return usecase.WBStatement{}, errors.New("Подключения недоступны")
	}
	c, ok := a.settings.snapshot().cfg.Connection(id)
	if !ok || c.Kind != desktopconfig.ConnWildberries || !c.Enabled {
		return usecase.WBStatement{}, errors.New("Выберите включенный кабинет Wildberries")
	}
	if !refresh {
		return a.marketLedger.WBStatement(id, from, to)
	}
	if first.Weekday() != time.Monday || last.Weekday() != time.Sunday || !last.Before(time.Now()) {
		return usecase.WBStatement{}, errors.New("Для финансовой сверки выберите полную прошедшую неделю: с понедельника по воскресенье")
	}
	client, err := a.settings.wbCabinet(id, liveEndpoints())
	if err != nil {
		return usecase.WBStatement{}, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	return a.refreshWBStatement(ctx, client, id, from, to, first, last)
}

func (a *App) refreshWBStatement(ctx context.Context, client *wildberries.Client, id, from, to string, first, last time.Time) (usecase.WBStatement, error) {
	at := time.Now()
	report, err := client.Finance(ctx, first, last)
	if err != nil {
		return usecase.WBStatement{}, errors.New(wbConnectionError(err))
	}
	rows, err := wbFinanceInputs(report)
	if err != nil {
		return usecase.WBStatement{}, err
	}
	control, err := client.FinanceControls(ctx, first, last)
	if err != nil {
		return usecase.WBStatement{}, errors.New(wbConnectionError(err))
	}
	controls, err := wbFinanceControls(control)
	if err != nil {
		return usecase.WBStatement{}, err
	}
	return a.marketLedger.ReplaceWBStatement(id, from, to, at, rows, controls)
}
