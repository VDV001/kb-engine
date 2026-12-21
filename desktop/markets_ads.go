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
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/filelock"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/ozonads"
	"github.com/daniil/kb-engine/internal/domain"
)

type adsCampaign struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type adsProduct struct {
	InCampaign        *bool    `json:"inCampaign,omitzero"`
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
	Pending        bool         `json:"pending,omitzero"`
	PendingMessage string       `json:"pendingMessage,omitempty"`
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
		return "Ozon не ответил вовремя. Повторите проверку отчёта"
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
	path := f.adsPendingPath(conn.Account)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return filelock.WithContext(ctx, path, func() error {
		return f.storeOzonAdsReplacementLocked(ctx, conn, previous, secret)
	})
}

func (f *folderSettings) storeOzonAdsReplacementLocked(ctx context.Context, conn desktopconfig.Connection, previous, secret string) error {
	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	cfg, err := desktopconfig.Read(f.path)
	if err != nil {
		return err
	}
	current, err := findOzonAdsConnection(cfg, conn.ID)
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

// readAdsClient uses the persisted connection for account-locked report work.
func (f *folderSettings) readAdsClient(id string, ep checkEndpoints) (ozonads.Client, error) {
	cfg, err := desktopconfig.Read(f.path)
	if err != nil {
		return ozonads.Client{}, err
	}
	conn, err := findOzonAdsConnection(cfg, id)
	if err != nil {
		return ozonads.Client{}, err
	}
	if !conn.Enabled {
		return ozonads.Client{}, errors.New("рекламный кабинет выключен")
	}
	secret, reason := f.connKey(conn)
	if reason != "" {
		return ozonads.Client{}, errors.New(reason)
	}
	return adsClient(ep, conn.Account, secret), nil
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

// MarketsOzonAdsPending checks local state without querying Ozon.
func (a *App) MarketsOzonAdsPending(id string) (*adsReportView, error) {
	conn, err := a.settings.ozonAdsConnection(id)
	if err != nil {
		return nil, err
	}
	job, err := readAdsPending(a.settings.adsPendingPath(conn.Account))
	if err != nil || job == nil {
		return nil, err
	}
	return new(job.view()), nil
}

// MarketsOzonAdsReport loads one CPC campaign for the selected date range.
func (a *App) MarketsOzonAdsReport(id, campaign, from, to string) (adsReportView, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()
	return a.settings.loadAdsReport(ctx, liveEndpoints(), id, campaign, from, to, time.Now)
}

// MarketsOzonAdsCheck resumes an existing job only, including automatic checks.
func (a *App) MarketsOzonAdsCheck(id, campaign, from, to string) (adsReportView, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()
	return a.settings.loadAdsReportMode(ctx, liveEndpoints(), id, campaign, from, to, time.Now, true)
}

func (f *folderSettings) loadAdsReport(ctx context.Context, ep checkEndpoints, id, campaign, from, to string, now func() time.Time) (adsReportView, error) {
	return f.loadAdsReportMode(ctx, ep, id, campaign, from, to, now, false)
}

func (f *folderSettings) loadAdsReportMode(ctx context.Context, ep checkEndpoints, id, campaign, from, to string, now func() time.Time, resumeOnly bool) (adsReportView, error) {
	cl, err := f.ozonAdsClient(id, ep)
	if err != nil {
		return adsReportView{}, err
	}
	if _, busy := f.adsRunning.LoadOrStore(cl.ClientID, struct{}{}); busy {
		return adsReportView{}, errors.New("для этого аккаунта Ozon уже готовится отчёт")
	}
	defer f.adsRunning.Delete(cl.ClientID)
	path := f.adsPendingPath(cl.ClientID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return adsReportView{}, err
	}
	var view adsReportView
	err = filelock.WithContext(ctx, path, func() error {
		current, err := f.readAdsClient(id, ep)
		if err != nil {
			return err
		}
		if current.ClientID != cl.ClientID {
			return errors.New("рекламный кабинет изменился")
		}
		view, err = f.loadAdsReportLocked(ctx, current, id, campaign, from, to, path, now, resumeOnly)
		return err
	})
	return view, err
}

func (f *folderSettings) loadAdsReportLocked(ctx context.Context, cl ozonads.Client, id, campaign, from, to, pendingPath string, now func() time.Time, resumeOnly bool) (adsReportView, error) {
	if err := ozonads.ValidateReportRequest(campaign, from, to, ""); err != nil {
		return adsReportView{}, errors.New(ozonAdsError(err))
	}
	job, err := readAdsPending(pendingPath)
	if err != nil {
		return adsReportView{}, err
	}
	if job != nil && !job.matches(campaign, from, to) {
		return job.view(), nil
	}
	if job == nil && resumeOnly {
		return f.completedAdsReport(id, campaign, from, to)
	}
	rows, pending, err := f.fetchAdsRows(ctx, cl, campaign, from, to, pendingPath, job, now)
	if pending != nil {
		return *pending, err
	}
	if err != nil {
		return adsReportView{}, err
	}
	view := adsViewWithBids(ctx, cl, campaign, from, to, rows, now)
	return f.persistAdsReport(id, cl, pendingPath, view)
}

func (f *folderSettings) completedAdsReport(id, campaign, from, to string) (adsReportView, error) {
	saved, err := f.lastAdsReport(id)
	if err != nil {
		return adsReportView{}, err
	}
	if saved != nil && saved.Campaign == campaign && saved.From == from && saved.To == to {
		return *saved, nil
	}
	return adsReportView{}, errors.New("незавершённый отчёт больше не найден. Загрузите статистику для выбранного периода")
}

func (j adsPendingJob) matches(campaign, from, to string) bool {
	return j.Campaign == campaign && j.From == from && j.To == to
}

func (f *folderSettings) fetchAdsRows(ctx context.Context, cl ozonads.Client, campaign, from, to, pendingPath string, job *adsPendingJob, now func() time.Time) ([]ozonads.Row, *adsReportView, error) {

	starting := job == nil
	job, err := prepareAdsJob(ctx, cl, campaign, from, to, pendingPath, job)
	if errors.Is(err, ozonads.ErrPreparing) {
		return nil, new(job.view()), nil
	}
	if err != nil {
		return nil, nil, err
	}
	reportCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	save := func(uuid string) error {
		return saveAdsPending(pendingPath, &adsPendingJob{Campaign: campaign, From: from, To: to, Created: job.Created, UUID: uuid})
	}
	var rows []ozonads.Row
	if starting {
		rows, err = cl.StartReport(reportCtx, campaign, from, to, func() error {
			job.Created = now().UTC()
			return saveAdsPending(pendingPath, job)
		}, save)
	} else {
		rows, err = cl.ResumeReport(reportCtx, campaign, from, to, job.UUID, save)
	}
	cancel()
	return finishAdsFetch(rows, err, pendingPath, job)
}

func prepareAdsJob(ctx context.Context, cl ozonads.Client, campaign, from, to, pendingPath string, job *adsPendingJob) (*adsPendingJob, error) {
	if job == nil {
		campaigns, err := cl.Campaigns(ctx)
		if err != nil {
			return nil, errors.New(ozonAdsError(err))
		}
		if !slices.ContainsFunc(campaigns, func(c ozonads.Campaign) bool { return c.ID == campaign }) {
			return nil, errors.New("в кабинете нет такой кампании с оплатой за клик")
		}
		return &adsPendingJob{Campaign: campaign, From: from, To: to}, nil
	}
	if job.UUID == "" {
		uuid, err := cl.RecoverReport(ctx, campaign, from, to, job.Created)
		if err != nil {
			return job, ozonads.ErrPreparing
		}
		job.UUID = uuid
		if err := saveAdsPending(pendingPath, job); err != nil {
			return nil, err
		}
	}
	return job, nil
}

func finishAdsFetch(rows []ozonads.Row, err error, pendingPath string, job *adsPendingJob) ([]ozonads.Row, *adsReportView, error) {
	if err == nil {
		return rows, nil, nil
	}
	if errors.Is(err, ozonads.ErrReportFailed) || errors.Is(err, ozonads.ErrReportMismatch) || errors.Is(err, ozonads.ErrSubmitRejected) {
		return nil, nil, errors.Join(errors.New(ozonAdsError(err)), clearAdsPending(pendingPath))
	}
	if errors.Is(err, ozonads.ErrPreparing) || job.UUID == "" {
		saved, readErr := readAdsPending(pendingPath)
		if readErr == nil && saved != nil {
			return nil, new(saved.view()), nil
		}
		return nil, nil, errors.New(ozonAdsError(errors.Join(err, readErr)))
	}
	return nil, nil, errors.New(ozonAdsError(err))
}

func adsViewWithBids(ctx context.Context, cl ozonads.Client, campaign, from, to string, rows []ozonads.Row, now func() time.Time) adsReportView {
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
			product.InCampaign = bids.Membership(row.SKU)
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

	return view
}

func (f *folderSettings) persistAdsReport(id string, cl ozonads.Client, pendingPath string, view adsReportView) (adsReportView, error) {
	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	current, err := f.readAdsClient(id, checkEndpoints{})
	if err != nil {
		return adsReportView{}, err
	}
	if current.ClientID != cl.ClientID || current.Secret != cl.Secret {
		return adsReportView{}, errors.New("подключение изменилось. Повторите проверку отчёта")
	}
	if err := f.saveAdsReport(id, view); err != nil {
		return adsReportView{}, fmt.Errorf("отчёт не сохранён на диске: %w", err)
	}
	if err := f.saveAdsHistory(id, view); err != nil {
		view.HistoryWarning = "Не удалось сохранить рекламные наблюдения на этом компьютере."
	}
	if err := clearAdsPending(pendingPath); err != nil {
		return adsReportView{}, err
	}
	return view, nil
}

// A single durable intent is scoped to the real Performance Client ID.
type adsPendingJob struct {
	Campaign string    `json:"campaign"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Created  time.Time `json:"created"`
	UUID     string    `json:"uuid,omitempty"`
}

func (j adsPendingJob) view() adsReportView {
	view := adsReportView{Campaign: j.Campaign, From: j.From, To: j.To, Model: "CPC", Pending: true}
	if j.UUID == "" {
		view.PendingMessage = "Запрос мог быть принят Ozon. Проверяем существующий отчёт; новый запрос не отправляется."
	}
	return view
}

func (f *folderSettings) adsPendingPath(account string) string {
	sum := sha256.Sum256([]byte(account))
	return filepath.Join(filepath.Dir(f.path), "ozon-ads", "pending", fmt.Sprintf("%x.json", sum))
}

func readAdsPending(path string) (*adsPendingJob, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var job adsPendingJob
	if err := json.Unmarshal(data, &job); err != nil || job.Created.IsZero() || ozonads.ValidateReportRequest(job.Campaign, job.From, job.To, job.UUID) != nil {
		return nil, errors.New("сохранённый запрос рекламного отчёта повреждён; обратитесь в поддержку DVK")
	}
	return &job, nil
}

func saveAdsPending(path string, job *adsPendingJob) error {
	if err := writeAdsFile(path, func(w io.Writer) error { return json.NewEncoder(w).Encode(job) }); err != nil {
		return err
	}
	// Sync the rename and the two directories that may have just been created.
	// ponytail: Windows directory handles do not support Sync; the file itself
	// is synced. Power-loss durability there needs a Windows-specific flush.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir := filepath.Dir(path)
	for range 3 {
		d, err := os.Open(dir)
		if err != nil {
			return err
		}
		if err := errors.Join(d.Sync(), d.Close()); err != nil {
			return err
		}
		dir = filepath.Dir(dir)
	}
	return nil
}

func clearAdsPending(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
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
