package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/ozonads"
)

type adsCampaign struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type adsProduct struct {
	SKU         string `json:"sku"`
	Impressions uint64 `json:"impressions"`
	Clicks      uint64 `json:"clicks"`
	Orders      uint64 `json:"orders"`
	Spend       string `json:"spend"`
	Sales       string `json:"sales"`
}

type adsReportView struct {
	Campaign string       `json:"campaign"`
	Model    string       `json:"model"`
	From     string       `json:"from"`
	To       string       `json:"to"`
	LoadedAt time.Time    `json:"loadedAt"`
	Rows     []adsProduct `json:"rows"`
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

func adsClient(ep checkEndpoints, clientID, secret string) ozonads.Client {
	return ozonads.Client{BaseURL: ep.OzonAds, ClientID: clientID, Secret: secret, HTTP: ep.HTTP}
}

func (f *folderSettings) addOzonAds(ctx context.Context, ep checkEndpoints, name, clientID, secret string) (connRow, error) {
	name, clientID, secret = strings.TrimSpace(name), strings.TrimSpace(clientID), strings.TrimSpace(secret)
	if clientID == "" || secret == "" {
		return connRow{}, errors.New("нужны Client ID и секрет из Ozon Seller → Настройки → API-ключи")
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
	if err := f.updateConfig(func(cfg *desktopconfig.Config) { cfg.Connections = append(cfg.Connections, conn) }); err != nil {
		return connRow{}, errors.Join(err, f.tokens.Delete(connKeyAccount(conn.ID)))
	}
	return f.ozonAdsConn(conn), nil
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
		r.Status = "нет секрета — подключите кабинет заново"
	default:
		r.Status = keychainNote
	}
	return r
}

func (f *folderSettings) ozonAdsConnection(id string) (desktopconfig.Connection, error) {
	conn, ok := f.snapshot().cfg.Connection(id)
	if !ok || conn.Kind != desktopconfig.ConnOzonAds {
		return desktopconfig.Connection{}, errors.New("рекламный кабинет не найден")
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
	ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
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
	for _, row := range rows {
		view.Rows = append(view.Rows, adsProduct{SKU: row.SKU, Impressions: row.Impressions,
			Clicks: row.Clicks, Orders: row.Orders, Spend: row.Spend.String(), Sales: row.Sales.String()})
	}

	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	if _, err := f.ozonAdsConnection(id); err != nil {
		return adsReportView{}, err
	}
	if err := f.saveAdsReport(id, view); err != nil {
		return adsReportView{}, fmt.Errorf("отчёт не сохранён на диске: %w", err)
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
	path := f.adsReportPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "report-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // после rename временного файла уже нет
	encodeErr := json.NewEncoder(tmp).Encode(view)
	if err := errors.Join(encodeErr, tmp.Close()); err != nil {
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
	return &view, nil
}

func (f *folderSettings) dropAdsReport(id string) error {
	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	err := os.Remove(f.adsReportPath(id))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("подключение убрано, но рекламный отчёт остался на диске: %w", err)
	}
	return nil
}
