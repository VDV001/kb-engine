package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/ozonads"
	"github.com/daniil/kb-engine/internal/domain"
)

type adsCampaign struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type adsProduct struct {
	SKU               string   `json:"sku"`
	Impressions       uint64   `json:"impressions"`
	Clicks            uint64   `json:"clicks"`
	CTR               *float64 `json:"ctr,omitzero"`
	Carts             *uint64  `json:"carts,omitzero"`
	SoldUnits         *uint64  `json:"soldUnits,omitzero"`
	Orders            *uint64  `json:"orders,omitzero"`
	Spend             string   `json:"spend"`
	Sales             string   `json:"sales,omitempty"`
	SalesConflict     bool     `json:"salesConflict,omitzero"`
	ModelAttributed   bool     `json:"modelAttributed,omitzero"`
	ModelSoldUnits    *uint64  `json:"modelSoldUnits,omitzero"`
	ModelRevenueKnown bool     `json:"modelRevenueKnown,omitzero"`
	ActualDRR         *float64 `json:"actualDrr,omitzero"`
	OverallDRR        *float64 `json:"overallDrr,omitzero"`
	AverageCPC        *float64 `json:"averageCpc,omitzero"`
	CurrentBid        string   `json:"currentBid,omitempty"`
	CompetitiveBid    string   `json:"competitiveBid,omitempty"`
}

type adsReportView struct {
	Campaign       string       `json:"campaign"`
	Model          string       `json:"model"`
	From           string       `json:"from"`
	To             string       `json:"to"`
	LoadedAt       time.Time    `json:"loadedAt"`
	BidsAt         *time.Time   `json:"bidsAt,omitzero"`
	BidsWarnings   []string     `json:"bidsWarnings,omitempty"`
	HistoryWarning string       `json:"historyWarning,omitempty"`
	Rows           []adsProduct `json:"rows"`
}

type adsScenarioView struct {
	ExpenseCap string   `json:"expenseCap"`
	DRR        *float64 `json:"drr,omitzero"`
}

// MarketsOzonAdsScenario calculates a local what-if at the observed click volume.
func (a *App) MarketsOzonAdsScenario(bid string, clicks uint64, reportedSales string) (adsScenarioView, error) {
	sales, err := adsScenarioSales(reportedSales)
	if err != nil {
		return adsScenarioView{}, err
	}
	cap, drr, err := domain.FixedVolumeCPC(bid, clicks, sales)
	if err != nil {
		return adsScenarioView{}, err
	}
	return adsScenarioView{ExpenseCap: cap.String(), DRR: drr}, nil
}

// MarketsOzonAdsTarget gives the maximum scenario bid for a chosen DRR.
func (a *App) MarketsOzonAdsTarget(target string, clicks uint64, reportedSales string) (string, error) {
	sales, err := adsScenarioSales(reportedSales)
	if err != nil {
		return "", err
	}
	bid, err := domain.TargetCPC(target, clicks, sales)
	if err != nil || bid == nil {
		return "", err
	}
	return bid.String(), nil
}

func adsScenarioSales(raw string) (domain.Money, error) {
	if raw == "" {
		return domain.Money{}, nil
	}
	sales, err := domain.ParseMoney(raw)
	if err != nil {
		return domain.Money{}, errors.New("сумма продаж в продвижении не читается")
	}
	return sales, nil
}

func (p *adsProduct) setActuals() {
	p.CTR = domain.CPCShare(float64(p.Clicks), float64(p.Impressions))
	spend, spendErr := domain.ParseMoney(p.Spend)
	if spendErr != nil {
		return
	}
	if p.Clicks != 0 {
		p.AverageCPC = new(float64(spend.Kopecks()) / 100 / float64(p.Clicks))
	}
	sales, salesErr := domain.ParseMoney(p.Sales)
	// A positive attributed DRR with positive spend cannot use zero
	// attributed sales as its denominator. Keep Ozon's reported DRR for
	// reconciliation and exclude the conflicting amount from calculations.
	if salesErr == nil && sales.Kopecks() == 0 && spend.Kopecks() > 0 &&
		p.ActualDRR != nil && *p.ActualDRR > 0 {
		p.Sales, p.SalesConflict = "", true
	}
	if p.ActualDRR == nil && salesErr == nil {
		p.ActualDRR = domain.CPCShare(float64(spend.Kopecks()), float64(sales.Kopecks()))
	}
}

func ozonAdsError(err error) string {
	switch {
	case errors.Is(err, ozonads.ErrUnauthorized):
		return "ключ Performance API не принят или отозван: проверьте Client ID и секрет в Ozon Seller → Настройки → API-ключи"
	case errors.Is(err, ozonads.ErrForbidden):
		return "у ключа Performance API нет доступа к этой статистике"
	case errors.Is(err, ozonads.ErrInvalidPeriod):
		return "выберите период до 62 дней включительно"
	case errors.Is(err, context.DeadlineExceeded):
		return "Ozon не успел подготовить отчёт: попробуйте снова"
	default:
		return "Ozon Реклама: " + err.Error()
	}
}

func ozonAdsBidError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Ozon не ответил вовремя"
	}
	if errors.Is(err, ozonads.ErrForbidden) {
		return "у ключа Performance API нет доступа к ставкам"
	}
	return ozonAdsError(err)
}

func adsClient(ep checkEndpoints, clientID, secret string) ozonads.Client {
	return ozonads.Client{BaseURL: ep.OzonAds, ClientID: clientID, Secret: secret, HTTP: ep.HTTP}
}

func hasOzonAdsAccount(conns []desktopconfig.Connection, clientID string) bool {
	return slices.ContainsFunc(conns, func(conn desktopconfig.Connection) bool {
		return conn.Kind == desktopconfig.ConnOzonAds && conn.Account == clientID
	})
}

var (
	errOzonAdsDuplicate = errors.New("этот Client ID уже подключён. В карточке кабинета нажмите «Заменить ключ»")
	errOzonAdsKeychain  = errors.New("нет доступа к Связке ключей. Разблокируйте её и повторите")
)

func (f *folderSettings) addOzonAds(ctx context.Context, ep checkEndpoints, name, clientID, secret string) (connRow, error) {
	name, clientID, secret = strings.TrimSpace(name), strings.TrimSpace(clientID), strings.TrimSpace(secret)
	if clientID == "" || secret == "" {
		return connRow{}, errors.New("нужны Client ID и секрет из Ozon Seller → Настройки → API-ключи")
	}
	if hasOzonAdsAccount(f.snapshot().cfg.Connections, clientID) {
		return connRow{}, errOzonAdsDuplicate
	}
	if name == "" {
		name = "Рекламный кабинет"
	}
	conn := desktopconfig.Connection{ID: "ozads-" + randomString()[:8], Kind: desktopconfig.ConnOzonAds, Name: name, Account: clientID, Enabled: true}
	if err := desktopconfig.CheckConnections([]desktopconfig.Connection{conn}); err != nil {
		return connRow{}, err
	}
	if _, err := adsClient(ep, clientID, secret).Campaigns(ctx); err != nil {
		return connRow{}, errors.New(ozonAdsError(err))
	}
	if err := f.tokens.Set(connKeyAccount(conn.ID), secret); err != nil {
		return connRow{}, fmt.Errorf("секрет не сохранён в Связке ключей: %w", err)
	}
	if err := f.updateConfigChecked(func(cfg *desktopconfig.Config) error {
		if hasOzonAdsAccount(cfg.Connections, clientID) {
			return errOzonAdsDuplicate
		}
		cfg.Connections = append(cfg.Connections, conn)
		return nil
	}); err != nil {
		return connRow{}, errors.Join(err, f.tokens.Delete(connKeyAccount(conn.ID)))
	}
	return f.ozonAdsConn(conn), nil
}

func (f *folderSettings) replaceOzonAdsSecret(ctx context.Context, ep checkEndpoints, id, secret string) (connRow, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return connRow{}, errors.New("введите новый Client secret")
	}
	conn, err := findOzonAdsConnection(f.snapshot().cfg, id)
	if err != nil {
		return connRow{}, err
	}
	account := connKeyAccount(id)
	previous, err := f.tokens.Get(account)
	if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return connRow{}, errOzonAdsKeychain
	}
	if _, err := adsClient(ep, conn.Account, secret).Campaigns(ctx); err != nil {
		return connRow{}, errors.New(ozonAdsError(err))
	}
	if err := f.storeOzonAdsReplacement(ctx, conn, previous, secret); err != nil {
		return connRow{}, err
	}
	current, err := findOzonAdsConnection(f.snapshot().cfg, id)
	if err != nil {
		return connRow{}, err
	}
	return f.ozonAdsConn(current), nil
}

func (f *folderSettings) storeOzonAdsReplacement(ctx context.Context, conn desktopconfig.Connection, previous, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := findOzonAdsConnection(f.cfg, conn.ID)
	if err != nil {
		return err
	}
	account := connKeyAccount(conn.ID)
	latest, err := f.tokens.Get(account)
	if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return errOzonAdsKeychain
	}
	if current.Account != conn.Account || latest != previous {
		return errors.New("подключение изменилось при проверке. Откройте замену ключа заново")
	}
	if err := f.tokens.Set(account, secret); err != nil {
		return errors.New("не удалось сохранить ключ в Связке ключей")
	}
	return nil
}

func (f *folderSettings) ozonAdsConn(conn desktopconfig.Connection) connRow {
	r := connRow{ID: conn.ID, Kind: string(conn.Kind), Name: conn.Name, Detail: "Ozon Performance API · оплата за клик",
		Section: "conn", Own: true, Enabled: conn.Enabled, UsedBy: []string{"Маркеты → Реклама"}}
	_, err := f.tokens.Get(connKeyAccount(conn.ID))
	switch {
	case !conn.Enabled:
		r.Status = "выключено"
	case err == nil:
		r.OK, r.Status = true, "секрет в Связке ключей"
	case errors.Is(err, keychain.ErrNotFound):
		r.Status = "нет секрета — замените ключ"
	default:
		r.Status = keychainNote
	}
	return r
}

func findOzonAdsConnection(cfg desktopconfig.Config, id string) (desktopconfig.Connection, error) {
	conn, ok := cfg.Connection(id)
	if !ok || conn.Kind != desktopconfig.ConnOzonAds {
		return desktopconfig.Connection{}, errors.New("рекламный кабинет не найден")
	}
	return conn, nil
}

func (f *folderSettings) ozonAdsConnection(id string) (desktopconfig.Connection, error) {
	conn, err := findOzonAdsConnection(f.snapshot().cfg, id)
	if err != nil {
		return desktopconfig.Connection{}, err
	}
	if !conn.Enabled {
		return desktopconfig.Connection{}, errors.New("рекламный кабинет выключен")
	}
	return conn, nil
}

func (f *folderSettings) ozonAdsClient(id string, ep checkEndpoints) (ozonads.Client, error) {
	conn, err := f.ozonAdsConnection(id)
	if err != nil {
		return ozonads.Client{}, err
	}
	secret, reason := f.connKey(conn)
	if reason != "" {
		return ozonads.Client{}, errors.New(reason)
	}
	return adsClient(ep, conn.Account, secret), nil
}

// AddOzonAdsConnection checks Performance API access before keeping the secret.
func (a *App) AddOzonAdsConnection(name, clientID, secret string) (connRow, error) {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.settings.addOzonAds(ctx, liveEndpoints(), name, clientID, secret)
}

// ReplaceOzonAdsSecret checks a new secret for the existing Performance account.
func (a *App) ReplaceOzonAdsSecret(id, secret string) (connRow, error) {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.settings.replaceOzonAdsSecret(ctx, liveEndpoints(), id, secret)
}

// MarketsOzonAdsCampaigns lists CPC campaigns for the selected advertising cabinet.
func (a *App) MarketsOzonAdsCampaigns(id string) ([]adsCampaign, error) {
	cl, err := a.settings.ozonAdsClient(id, liveEndpoints())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	campaigns, err := cl.Campaigns(ctx)
	if err != nil {
		return nil, errors.New(ozonAdsError(err))
	}
	out := make([]adsCampaign, 0, len(campaigns))
	for _, c := range campaigns {
		out = append(out, adsCampaign{ID: c.ID, Title: c.Title})
	}
	return out, nil
}

// MarketsOzonAdsLast returns the latest saved report of an enabled cabinet.
func (a *App) MarketsOzonAdsLast(id string) (*adsReportView, error) {
	if _, err := a.settings.ozonAdsConnection(id); err != nil {
		return nil, err
	}
	return a.settings.lastAdsReport(id)
}

// MarketsOzonAdsReport loads one CPC campaign for the selected date range.
func (a *App) MarketsOzonAdsReport(id, campaign, from, to string) (adsReportView, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 105*time.Second)
	defer cancel()
	return a.settings.loadAdsReport(ctx, liveEndpoints(), id, campaign, from, to, time.Now)
}

func (f *folderSettings) loadAdsReport(ctx context.Context, ep checkEndpoints, id, campaign, from, to string, now func() time.Time) (adsReportView, error) {
	cl, err := f.ozonAdsClient(id, ep)
	if err != nil {
		return adsReportView{}, err
	}
	// Performance API позволяет одну выгрузку на аккаунт, даже если локальных подключений несколько.
	if _, busy := f.adsRunning.LoadOrStore(cl.ClientID, struct{}{}); busy {
		return adsReportView{}, errors.New("для этого аккаунта Ozon уже готовится отчёт")
	}
	defer f.adsRunning.Delete(cl.ClientID)
	campaigns, err := cl.Campaigns(ctx)
	if err != nil {
		return adsReportView{}, errors.New(ozonAdsError(err))
	}
	if !slices.ContainsFunc(campaigns, func(c ozonads.Campaign) bool { return c.ID == campaign }) {
		return adsReportView{}, errors.New("в кабинете нет такой кампании с оплатой за клик")
	}
	rows, err := cl.Report(ctx, campaign, from, to)
	if err != nil {
		return adsReportView{}, errors.New(ozonAdsError(err))
	}
	view := adsReportView{Campaign: campaign, Model: "CPC", From: from, To: to, LoadedAt: now(), Rows: make([]adsProduct, 0, len(rows))}
	skus := make([]string, 0, len(rows))
	for _, row := range rows {
		skus = append(skus, row.SKU)
	}
	if len(skus) > 0 {
		bidCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		bids := cl.Bids(bidCtx, campaign, skus)
		cancel()
		if len(bids.Current)+len(bids.Competitive) > 0 {
			view.BidsAt = new(now())
		}
		for _, source := range []struct {
			label string
			err   error
		}{{"Текущие ставки", bids.CurrentErr}, {"Конкурентные ставки", bids.CompetitiveErr}} {
			if source.err != nil {
				view.BidsWarnings = append(view.BidsWarnings, source.label+" не удалось загрузить полностью: "+ozonAdsBidError(source.err))
			}
		}
		for _, row := range rows {
			product := adsProduct{SKU: row.SKU, Impressions: row.Impressions, Clicks: row.Clicks, Carts: row.Carts, SoldUnits: row.SoldUnits,
				Spend:     row.Spend.String(),
				ActualDRR: row.ReportedDRR, OverallDRR: row.OverallDRR,
				CurrentBid: bids.Current[row.SKU], CompetitiveBid: bids.Competitive[row.SKU]}
			product.ModelAttributed = row.HasModelAttribution()
			if product.ModelAttributed {
				product.ModelSoldUnits = row.ModelSoldUnits
				product.ModelRevenueKnown = row.ModelSales != nil
			}
			if !row.OrdersUnavailable {
				product.Orders = new(row.Orders)
			}
			if !row.SalesUnavailable {
				product.Sales = row.Sales.String()
			}
			if product.OverallDRR == nil && row.OverallSales != nil {
				product.OverallDRR = domain.CPCShare(float64(row.Spend.Kopecks()), float64(row.OverallSales.Kopecks()))
			}
			product.setActuals()
			view.Rows = append(view.Rows, product)
		}
	}

	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	if _, err := f.ozonAdsConnection(id); err != nil {
		return adsReportView{}, err
	}
	if err := f.saveAdsReport(id, view); err != nil {
		return adsReportView{}, fmt.Errorf("отчёт не сохранён на диске: %w", err)
	}
	if err := f.saveAdsHistory(id, view); err != nil {
		view.HistoryWarning = "Не удалось сохранить рекламные наблюдения на этом компьютере."
	}
	return view, nil
}

func (f *folderSettings) adsReportPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(filepath.Dir(f.path), "ozon-ads", fmt.Sprintf("%x.json", sum))
}

// ponytail: one report per advertising cabinet. A new successful load replaces
// it atomically. To compare periods, store reports by campaign and date range.
func (f *folderSettings) saveAdsReport(id string, view adsReportView) error {
	return writeAdsFile(f.adsReportPath(id), func(w io.Writer) error {
		return json.NewEncoder(w).Encode(view)
	})
}

func writeAdsFile(path string, write func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "report-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // после rename временного файла уже нет
	writeErr := write(tmp)
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (f *folderSettings) lastAdsReport(id string) (*adsReportView, error) {
	data, err := os.ReadFile(f.adsReportPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var view adsReportView
	if err := json.Unmarshal(data, &view); err != nil {
		return nil, fmt.Errorf("сохранённый рекламный отчёт не читается: %w", err)
	}
	for i := range view.Rows {
		row := &view.Rows[i]
		if row.ModelAttributed && row.ModelSoldUnits != nil && *row.ModelSoldUnits > 0 && !row.ModelRevenueKnown && row.Sales != "" {
			// A cached combined quantity without verified model revenue cannot
			// be paired with the stored sales amount or its computed DRR.
			row.Sales, row.ActualDRR = "", nil
		}
		row.setActuals() // также для снимков до добавления CTR и ДРР
	}
	return &view, nil
}

func (f *folderSettings) dropAdsReport(id string) error {
	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	err := os.Remove(f.adsReportPath(id))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err := errors.Join(err, os.RemoveAll(f.adsHistoryDir(id))); err != nil {
		return fmt.Errorf("подключение убрано, но рекламные данные остались на диске: %w", err)
	}
	return nil
}
