package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/mpstats"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
	"github.com/daniil/kb-engine/internal/adapter/ozonads"
	"github.com/daniil/kb-engine/internal/adapter/wildberries"
)

// «Проверить» у каждого подключения (отзыв владельца 13.11): живой запрос
// туда, куда подключение ходит, и итог одной строкой для человека. Ключ
// MPStats — подключение, как кабинет Ozon: проверяется до сохранения.

// checkTimeout — на одну проверку: остатки Ozon — пара страниц.
const checkTimeout = 30 * time.Second

// checkEndpoints — адреса API; в окне — настоящие, в тестах — поддельные.
type checkEndpoints struct {
	Ozon, OzonAds, MPStats                    string
	WBAnalytics, WBFinance, WBFinanceControls string
	HTTP                                      *http.Client
}

func liveEndpoints() checkEndpoints {
	return checkEndpoints{Ozon: ozon.DefaultURL, OzonAds: ozonads.DefaultURL, MPStats: mpstats.DefaultURL}
}

// connCheck — итог «Проверить».
type connCheck struct {
	OK          bool   `json:"ok"`
	Note        string `json:"note"`
	Unavailable bool   `json:"unavailable,omitzero"`
}

func checked(note string) connCheck { return connCheck{OK: true, Note: note} }
func failed(note string) connCheck  { return connCheck{Note: note} }

// AddMPStatsConnection saves an MPStats key after a live check.
// share — данные MPStats разрешено давать модели чата.
func (a *App) AddMPStatsConnection(name, key string, share bool) (connRow, error) {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.settings.addMPStats(ctx, liveEndpoints(), name, key, share)
}

// CheckOzonCredentials checks a draft cabinet without accessing saved connections.
func (a *App) CheckOzonCredentials(clientID, key string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.checkOzonCredentials(ctx, liveEndpoints(), clientID, key)
}

func (a *App) checkOzonCredentials(ctx context.Context, ep checkEndpoints, clientID, key string) connCheck {
	clientID, key = strings.TrimSpace(clientID), strings.TrimSpace(key)
	if err := validateOzonCredentials(clientID, key); err != nil {
		return failed(err.Error())
	}
	const deactivated = "ключ Ozon Seller деактивирован (403) — создайте новый ключ в кабинете Ozon, введите его в эту форму и повторите проверку"
	return checkOzon(ctx, ozon.Client{BaseURL: ep.Ozon, ClientID: clientID, Key: key, HTTP: ep.HTTP}, "Ozon", deactivated)
}

// addOzonConnection is the native save path; no credentials are stored until
// the read-only Seller API probe succeeds.
func (a *App) addOzonConnection(ctx context.Context, ep checkEndpoints, name, clientID, key string, share bool) (connRow, error) {
	if result := a.checkOzonCredentials(ctx, ep, clientID, key); !result.OK {
		return connRow{}, errors.New(result.Note)
	}
	return a.settings.AddOzon(name, clientID, key, share)
}

// CheckWildberriesCredentials probes draft analytics access without saving a token.
func (a *App) CheckWildberriesCredentials(key string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, wbCheckTimeout)
	defer cancel()
	_, result := a.settings.probeWBDraft(ctx, liveEndpoints(), key)
	return result
}

func checkWildberriesCredentials(ctx context.Context, ep checkEndpoints, key string) connCheck {
	key = strings.TrimSpace(key)
	if key == "" {
		return failed("Укажите токен Wildberries")
	}
	return checkWildberries(ctx, &wildberries.Client{Token: key, HTTP: ep.HTTP, AnalyticsURL: ep.WBAnalytics})
}

// CheckYandexMarketCredentials reads the campaign without saving credentials.
func (a *App) CheckYandexMarketCredentials(campaign, key string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	if strings.TrimSpace(key) == "" {
		return failed("Укажите API-ключ Яндекс Маркета")
	}
	return checkYandexMarket(ctx, campaign, strings.TrimSpace(key))
}

// CheckMPStatsCredentials checks the draft API token without writing it.
func (a *App) CheckMPStatsCredentials(key string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return checkMPStatsCredentials(ctx, liveEndpoints(), key)
}

func checkMPStatsCredentials(ctx context.Context, ep checkEndpoints, key string) connCheck {
	key = strings.TrimSpace(key)
	if key == "" {
		return failed("Укажите ключ API MPStats")
	}
	l, err := (mpstats.Client{BaseURL: ep.MPStats, Token: key, HTTP: ep.HTTP}).Limits(ctx)
	if err != nil {
		return failed(mpstatsMessage(err))
	}
	return checked(fmt.Sprintf("ключ принят · запросов тарифа потрачено %d из %d", l.Used, l.Available))
}

// CheckOzonAdsCredentials probes a new or replacement Performance secret.
func (a *App) CheckOzonAdsCredentials(id, clientID, secret string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.checkOzonAdsCredentials(ctx, liveEndpoints(), id, clientID, secret)
}

func (a *App) checkOzonAdsCredentials(ctx context.Context, ep checkEndpoints, id, clientID, secret string) connCheck {
	if id != "" {
		conn, err := findOzonAdsConnection(a.settings.snapshot().cfg, id)
		if err != nil {
			return failed(err.Error())
		}
		clientID = conn.Account
	}
	clientID, secret = strings.TrimSpace(clientID), strings.TrimSpace(secret)
	if clientID == "" || secret == "" {
		return failed("Укажите Client ID и секрет Ozon")
	}
	return checkOzonAds(ctx, adsClient(ep, clientID, secret))
}

// CheckSpeechCredentials uses the same /models probe as an existing speech connection.
func (a *App) CheckSpeechCredentials(base, key string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return checkSpeechCredentials(ctx, liveEndpoints(), base, key)
}

func checkSpeechCredentials(ctx context.Context, ep checkEndpoints, base, key string) connCheck {
	base = strings.TrimSpace(base)
	if err := desktopconfig.CheckServerURL(base); err != nil {
		return failed(err.Error())
	}
	status, body, err := getWithKey(ctx, strings.TrimRight(base, "/")+"/models", strings.TrimSpace(key), ep.HTTP)
	if err != nil {
		return connCheck{Unavailable: true, Note: "Сервер распознавания не отвечает — подключение можно сохранить без проверки."}
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented {
		return connCheck{Unavailable: true, Note: "Сервер не поддерживает /models. Проверьте путь и адрес; для сервера диктовки можно продолжить без этой проверки."}
	}
	if status >= 200 && status <= 299 {
		var list struct{ Data []struct{ ID string } }
		if json.Unmarshal(body, &list) != nil || list.Data == nil {
			return connCheck{Unavailable: true, Note: "Ответ /models не содержит списка моделей — подключение можно сохранить без проверки."}
		}
		for _, model := range list.Data {
			if strings.TrimSpace(model.ID) == "" {
				return connCheck{Unavailable: true, Note: "Ответ /models не содержит корректного списка моделей — подключение можно сохранить без проверки."}
			}
		}
		return checked("Сервер отвечает · /models доступен")
	}
	return checkOpenAIResponse(status, body, err, "сервер распознавания")
}

// CheckConnection is the «Проверить» button of a connection row.
func (a *App) CheckConnection(id string) connCheck {
	timeout := checkTimeout
	if c, ok := a.settings.snapshot().cfg.Connection(id); ok && c.Kind == desktopconfig.ConnWildberries {
		timeout = wbCheckTimeout
	}
	ctx, cancel := context.WithTimeout(a.ctx, timeout)
	defer cancel()
	if c, ok := a.settings.snapshot().cfg.Connection(id); ok && c.Kind == desktopconfig.ConnGoogle {
		if !c.Enabled {
			return failed("подключение выключено — включите его, чтобы проверить")
		}
		return a.google.check(ctx, id)
	}
	return a.settings.checkConn(ctx, id, liveEndpoints())
}

func (f *folderSettings) addMPStats(ctx context.Context, ep checkEndpoints, name, key string, share bool) (connRow, error) {
	name, key = strings.TrimSpace(name), strings.TrimSpace(key)
	if key == "" {
		return connRow{}, errors.New("нужен ключ API: MPStats → Профиль → API")
	}
	if name == "" {
		name = "MPStats"
	}
	if check := checkMPStatsCredentials(ctx, ep, key); !check.OK {
		return connRow{}, errors.New(check.Note)
	}
	conn := desktopconfig.Connection{ID: "mpstats-" + randomString()[:8], Kind: desktopconfig.ConnMPStats, Name: name, Enabled: true, Share: share}
	if err := desktopconfig.CheckConnections([]desktopconfig.Connection{conn}); err != nil {
		return connRow{}, err
	}
	if err := f.tokens.Set(connKeyAccount(conn.ID), key); err != nil {
		return connRow{}, fmt.Errorf("ключ не сохранен в Связке ключей: %w", err)
	}
	if err := f.updateConfig(func(cfg *desktopconfig.Config) { cfg.Connections = append(cfg.Connections, conn) }); err != nil {
		_ = f.tokens.Delete(connKeyAccount(conn.ID))
		return connRow{}, err
	}
	return f.mpstatsConn(conn), nil
}

func (f *folderSettings) mpstatsConn(c desktopconfig.Connection) connRow {
	r := connRow{ID: c.ID, Kind: "mpstats", Name: c.Name, Detail: "аналитика ниш Ozon по ключу API, только чтение",
		UsedBy: []string{"Маркеты → Прогноз: ниша по дням"}, Section: "conn", Own: true, Enabled: c.Enabled, Share: c.Share}
	_, err := f.tokens.Get(connKeyAccount(c.ID))
	switch {
	case !c.Enabled:
		r.Status = "выключено"
	case err == nil:
		r.Status, r.OK = "ключ в Связке ключей", true
	case !errors.Is(err, keychain.ErrNotFound):
		r.Status = keychainNote
	default:
		r.Status = "нет ключа — добавьте заново"
	}
	return r
}

// mpstatsMessage says what went wrong in words a seller understands.
func mpstatsMessage(err error) string {
	switch {
	case errors.Is(err, mpstats.ErrUnauthorized):
		return "ключ MPStats не принят: скопируйте его заново в MPStats → Профиль → API"
	case errors.Is(err, mpstats.ErrForbidden):
		return mpstats.ErrForbidden.Error()
	case errors.Is(err, mpstats.ErrRedirect):
		return mpstats.ErrRedirect.Error()
	case errors.Is(err, mpstats.ErrInsecureURL):
		return mpstats.ErrInsecureURL.Error()
	case errors.Is(err, mpstats.ErrQuota):
		return "лимит запросов тарифа MPStats исчерпан — дождитесь нового периода тарифа"
	case errors.Is(err, mpstats.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return "MPStats не ответил вовремя — он бывает занят, попробуйте через минуту"
	case errors.Is(err, mpstats.ErrDropped):
		return "MPStats оборвал соединение и после повторов — он перегружен, попробуйте через минуту"
	}
	return cmp.Or(networkNote(err), "MPStats не ответил — проверьте подключение и доступность сервиса")
}

// checkConn checks connection id (all kinds but Google, у него свой вход).
func (f *folderSettings) checkConn(ctx context.Context, id string, ep checkEndpoints) connCheck {
	cfg := f.snapshot().cfg
	if id == chatKeyAccount {
		return f.checkModel(ctx, cfg.Chat.WithDefaults(), ep.HTTP)
	}
	if url := f.savedURL(id); url != "" {
		if _, err := f.CheckServer(id, url, ""); err != nil {
			return failed(err.Error())
		}
		return checked("сервер отвечает, токен принят")
	}
	c, ok := cfg.Connection(id)
	if !ok {
		return failed("подключение не найдено — обновите список")
	}
	if !c.Enabled {
		return failed("подключение выключено — включите его, чтобы проверить")
	}
	key, bad := f.connKey(c)
	if bad != "" {
		return failed(bad)
	}
	return f.checkSavedConn(ctx, c, key, ep)
}

func (f *folderSettings) checkSavedConn(ctx context.Context, c desktopconfig.Connection, key string, ep checkEndpoints) connCheck {
	switch c.Kind {
	case desktopconfig.ConnYandexMarket:
		return checkYandexMarket(ctx, c.Account, key)
	case desktopconfig.ConnWildberries:
		client, err := f.wbCabinet(c.ID, ep)
		if err != nil {
			return failed(err.Error())
		}
		return checkWildberries(ctx, client)
	case desktopconfig.ConnOzon:
		return checkOzon(ctx, ozon.Client{BaseURL: ep.Ozon, ClientID: c.Account, Key: key, HTTP: ep.HTTP}, c.Name, errOzonSellerKeyDeactivated.Error())
	case desktopconfig.ConnOzonAds:
		return checkOzonAds(ctx, adsClient(ep, c.Account, key))
	case desktopconfig.ConnMPStats:
		return checkMPStatsCredentials(ctx, ep, key)
	case desktopconfig.ConnSpeech:
		return checkSpeechCredentials(ctx, ep, c.URL, key)
	}
	return failed("этот вид подключения проверить нельзя")
}

func checkOzonAds(ctx context.Context, cl ozonads.Client) connCheck {
	campaigns, err := cl.Campaigns(ctx)
	if err != nil {
		return failed(ozonAdsError(err))
	}
	return checked(fmt.Sprintf("ключ принят · кампаний с оплатой за клик: %d", len(campaigns)))
}

func checkOzon(ctx context.Context, cl ozon.Client, name, deactivated string) connCheck {
	st, err := cl.Stocks(ctx)
	if err != nil {
		switch {
		case errors.Is(err, ozon.ErrKeyDeactivated):
			return failed(deactivated)
		case errors.Is(err, ozon.ErrUnauthorized):
			return failed("ключ кабинета «" + name + "» не принят: проверьте Client-Id и ключ в Ozon Seller → Настройки → Seller API")
		case errors.Is(err, ozon.ErrForbidden), errors.Is(err, ozon.ErrTooMany), errors.Is(err, ozon.ErrTooBig):
			return failed(ozonErr(name, err).Error())
		case errors.Is(err, context.DeadlineExceeded):
			return failed("Ozon не ответил вовремя — попробуйте проверить еще раз")
		default:
			// Ответ API может содержать переданный ключ; наружу его не передаем.
			return failed(cmp.Or(networkNote(err), "Ozon не удалось проверить — попробуйте еще раз"))
		}
	}
	return checked(fmt.Sprintf("ключ принят · товаров в кабинете %d", len(st)))
}

// checkOpenAI asks an OpenAI-compatible server for /models: зеленое — только
// 2xx; 401 — ключ, 403 — доступ, 429 — занят, 404 и перенаправление — не тот путь (ревью #605).
func checkOpenAI(ctx context.Context, base, key string, hc *http.Client, what string) connCheck {
	status, body, err := getWithKey(ctx, strings.TrimRight(base, "/")+"/models", key, hc)
	return checkOpenAIResponse(status, body, err, what)
}

func checkOpenAIResponse(status int, body []byte, err error, what string) connCheck {
	switch {
	case err != nil:
		return failed(what + ": " + cmp.Or(networkNote(err), "не удалось получить ответ"))
	case status == http.StatusForbidden:
		return failed(what + ": " + modelForbidden)
	case status == http.StatusUnauthorized:
		return failed("ключ не принят: " + what + " ответил " + fmt.Sprint(status))
	case status == http.StatusTooManyRequests:
		return failed(what + " занят (429) — попробуйте через минуту")
	case status >= 500:
		return failed(fmt.Sprintf("%s отвечает ошибкой %d — попробуйте позже", what, status))
	case status < 200 || status > 299:
		return failed(fmt.Sprintf("%s ответил %d — проверьте путь: адрес обычно кончается на /v1", what, status))
	}
	var list struct{ Data []json.RawMessage }
	if json.Unmarshal(body, &list) == nil && len(list.Data) > 0 {
		return checked(fmt.Sprintf("%s отвечает · моделей %d", what, len(list.Data)))
	}
	return checked(what + " отвечает")
}

// checkModel checks the chat model: у Vercel AI Gateway — баланс по ключу
// (/credits без ключа не отвечает), у остальных — /models.
func (f *folderSettings) checkModel(ctx context.Context, c desktopconfig.Chat, hc *http.Client) connCheck {
	if c.Local() {
		return checkOpenAI(ctx, c.URL, "", hc, "модель на этом Маке")
	}
	key, err := f.chatKey(c.URL)
	if errors.Is(err, errChatKeyPending) || errors.Is(err, errChatAddressChanged) {
		return failed(err.Error())
	}
	if err != nil {
		return failed("ключа модели нет в Связке ключей — впишите его в «Чат и модель»")
	}
	if modelProvider(c) == "Vercel AI Gateway" {
		status, body, err := getWithKey(ctx, strings.TrimRight(c.URL, "/")+"/credits", key, hc)
		var cr struct{ Balance string }
		if err == nil && status == http.StatusOK && json.Unmarshal(body, &cr) == nil && cr.Balance != "" {
			return checked("ключ принят · баланс шлюза $" + cr.Balance)
		}
		if err == nil && status == http.StatusForbidden {
			return failed(modelForbidden)
		}
		if err == nil && status == http.StatusUnauthorized {
			return failed("ключ шлюза не принят: впишите его заново в «Чат и модель»")
		}
	}
	return checkOpenAI(ctx, c.URL, key, hc, "сервер модели")
}

func getWithKey(ctx context.Context, u, key string, hc *http.Client) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Timeout: checkTimeout}
	if hc != nil {
		cp := *hc
		client = &cp
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse } // ключ — только на этот адрес
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, err
}

// check checks a Google connection: обновить вход и спросить, чей он.
func (g *googleDesk) check(ctx context.Context, id string) connCheck {
	c, at, err := g.token(ctx, id)
	if err != nil {
		return failed(err.Error())
	}
	who, err := c.Account(ctx, at)
	if err != nil {
		return failed(googleErr(err).Error())
	}
	return checked("вход действует · " + who)
}

// connKey reads the connection's key; bad — почему проверить нельзя.
// Распознаванию речи ключ не обязателен.
func (f *folderSettings) connKey(c desktopconfig.Connection) (key, bad string) {
	key, err := f.tokens.Get(connKeyAccount(c.ID))
	switch {
	case errors.Is(err, keychain.ErrNotFound) && (c.Kind == desktopconfig.ConnOzonAds || c.Kind == desktopconfig.ConnOzon):
		return "", "ключа нет в Связке ключей — в карточке кабинета нажмите «Заменить ключ»"
	case errors.Is(err, keychain.ErrNotFound) && c.Kind != desktopconfig.ConnSpeech:
		return "", "ключа нет в Связке ключей — удалите подключение и добавьте заново"
	case err != nil && !errors.Is(err, keychain.ErrNotFound):
		return "", keychainNote
	}
	return key, ""
}
