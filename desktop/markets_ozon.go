package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/filelock"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/markets"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Кабинет Ozon — подключение окна (#580): Client-Id в config.json, ключ в
// Связке ключей. «Магазин» читает кабинет по API только на чтение и дает
// советы; ключ уходит только на api-seller.ozon.ru.

// ozonDays — за сколько дней «Магазин» берет отправления: столько же отдает
// аналитика Ozon.
const ozonDays = 90

// ozonTimeout — на чтение кабинета: 3 700 отправлений — около 40 страниц,
// начисления — запрос на день, 90 дней — около 11 секунд (замер 13.11).
const ozonTimeout = 5 * time.Minute

// AddOzon saves an Ozon cabinet as a connection.
func (f *folderSettings) AddOzon(name, clientID, key string, share bool) (connRow, error) {
	name, clientID, key = strings.TrimSpace(name), strings.TrimSpace(clientID), strings.TrimSpace(key)
	if err := validateOzonCredentials(clientID, key); err != nil {
		return connRow{}, err
	}
	if name == "" {
		name = "Ozon " + clientID
	}
	conn := desktopconfig.Connection{ID: "ozon-" + randomString()[:8], Kind: desktopconfig.ConnOzon, Name: name, Account: clientID, Enabled: true, Share: share}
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
	return f.ozonConn(conn), nil
}

func validateOzonCredentials(clientID, key string) error {
	if clientID == "" || strings.IndexFunc(clientID, func(r rune) bool { return !unicode.IsDigit(r) }) >= 0 {
		return errors.New("Client-Id — номер кабинета из цифр: Ozon Seller → Настройки → Seller API")
	}
	if key == "" {
		return errors.New("нужен API-ключ: Ozon Seller → Настройки → Seller API")
	}
	return nil
}

// ReplaceOzonSellerKey checks a new Seller key against the saved Client-Id.
func (a *App) ReplaceOzonSellerKey(id, key string) (connRow, error) {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.replaceOzonSellerKey(ctx, liveEndpoints(), id, key)
}

func (a *App) replaceOzonSellerKey(ctx context.Context, ep checkEndpoints, id, key string) (connRow, error) {
	f := a.settings
	conn, err := f.ozonCabinetConn(id)
	if err != nil {
		return connRow{}, err
	}
	key = strings.TrimSpace(key)
	if err := validateOzonCredentials(conn.Account, key); err != nil {
		return connRow{}, err
	}
	account := connKeyAccount(id)
	previous, err := f.ozonStoredKey(account)
	if err != nil {
		return connRow{}, err
	}
	if result := a.checkOzonCredentials(ctx, ep, conn.Account, key); !result.OK {
		return connRow{}, errors.New(result.Note)
	}
	if err := f.storeOzonSellerKey(ctx, conn, previous, key); err != nil {
		return connRow{}, err
	}
	return f.ozonConn(conn), nil
}

// Compare against the actual Keychain even if another window populated the cache.
func (f *folderSettings) ozonStoredKey(account string) (string, error) {
	store := f.tokens
	if cache, ok := store.(*cachedTokens); ok {
		store = cache.inner
	}
	key, err := store.Get(account)
	if errors.Is(err, keychain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("не удалось прочитать ключ Ozon в Связке ключей")
	}
	return key, nil
}

func (f *folderSettings) storeOzonSellerKey(ctx context.Context, conn desktopconfig.Connection, previous, key string) error {
	// Match updateConfigChecked's lock order. The Seller probe runs outside both locks.
	f.mu.Lock()
	defer f.mu.Unlock()
	changed := errors.New("во время проверки изменились данные подключения. Повторите замену ключа")
	locked := false
	err := filelock.WithContext(ctx, f.path, func() error {
		locked = true
		cfg, err := desktopconfig.Read(f.path)
		if err != nil {
			return errors.New("не удалось прочитать настройки подключений")
		}
		current, ok := cfg.Connection(conn.ID)
		local, _ := f.cfg.Connection(conn.ID)
		if !ok || current != conn || local != conn {
			return changed
		}
		account := connKeyAccount(conn.ID)
		latest, err := f.ozonStoredKey(account)
		if err != nil {
			return err
		}
		if latest != previous {
			return changed
		}
		if ctx.Err() != nil {
			return errors.New("проверка ключа прервана. Повторите замену")
		}
		return f.writeOzonKey(account, previous, key)
	})
	if !locked {
		return errors.New("не удалось заблокировать настройки подключений. Повторите замену ключа")
	}
	return err
}

// Called under the lock after the new key passed the provider check.
func (f *folderSettings) writeOzonKey(account, previous, key string) error {
	if err := f.tokens.Set(account, key); err == nil {
		return nil
	}
	// On macOS the write can succeed before the verification read fails.
	stored, readErr := f.ozonStoredKey(account)
	switch {
	case readErr == nil && stored == key:
		return nil
	case readErr == nil && stored == previous:
		return errors.New("не удалось сохранить ключ Ozon в Связке ключей")
	default:
		return errors.New("не удалось подтвердить сохранение ключа Ozon. Проверьте подключение")
	}
}

func (f *folderSettings) ozonConn(c desktopconfig.Connection) connRow {
	r := connRow{ID: c.ID, Kind: "ozon", Name: c.Name, Detail: "Ozon Seller API, только чтение · Client-Id " + c.Account,
		UsedBy: []string{"Маркеты → Магазин", "Маркеты → Прогноз"}, Section: "conn", Own: true, Enabled: c.Enabled, Share: c.Share}
	if c.Share {
		r.UsedBy = append(r.UsedBy, "чат: цифры магазина уходят провайдеру модели")
	}
	_, err := f.tokens.Get(connKeyAccount(c.ID))
	switch {
	case !c.Enabled:
		r.Status = "выключено"
	case err == nil:
		r.Status, r.OK = "ключ в Связке ключей", true
	case !errors.Is(err, keychain.ErrNotFound):
		r.Status = keychainNote
	default:
		r.Status = "нет ключа — замените ключ"
	}
	return r
}

// shopStage — пройденный этап загрузки кабинета для полосы окна; load —
// номер загрузки от окна: событие запоздавшей прежней загрузки окно отбросит.
type shopStage struct {
	Load  int    `json:"load"`
	Stage string `json:"stage"`
}

// MarketsOzon reads the shop from an Ozon cabinet for the last 90 days; этапы
// уходят окну событием «markets:stage» с номером load.
func (a *App) MarketsOzon(id string, load int) (shopView, error) {
	ctx, cancel := context.WithTimeout(a.ctx, ozonTimeout)
	defer cancel()
	stage := func(s string) { runtime.EventsEmit(a.ctx, "markets:stage", shopStage{load, s}) }
	return a.settings.ozonShop(ctx, ozon.DefaultURL, nil, id, time.Now(), stage)
}

// ozonCabinet returns the client of cabinet id with its key from the keychain.
func (f *folderSettings) ozonCabinet(id, base string, hc *http.Client) (ozon.Client, desktopconfig.Connection, error) {
	c, err := f.ozonCabinetConn(id)
	if err != nil {
		return ozon.Client{}, c, err
	}
	if !c.Enabled {
		return ozon.Client{}, c, fmt.Errorf("подключение «%s» выключено", c.Name)
	}
	key, err := f.tokens.Get(connKeyAccount(id))
	if err != nil {
		if errors.Is(err, keychain.ErrNotFound) {
			return ozon.Client{}, c, fmt.Errorf("ключа кабинета «%s» нет в Связке ключей — замените ключ в «Подключениях»", c.Name)
		}
		return ozon.Client{}, c, keychainNote2(err)
	}
	return ozon.Client{BaseURL: base, ClientID: c.Account, Key: key, HTTP: hc}, c, nil
}

// ozonWindow — 90 дней до вчерашнего включительно: сегодняшние отправления еще идут.
func ozonWindow(now time.Time) (from, to time.Time) {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	to = day.AddDate(0, 0, -1)
	return to.AddDate(0, 0, -(ozonDays - 1)), to
}

// ozonShop reads cabinet id through base: отправления за 90 дней и остатки сейчас.
// stage узнает о каждом прочитанном списке; nil — не сообщать.
func (f *folderSettings) ozonShop(ctx context.Context, base string, hc *http.Client, id string, now time.Time, stage func(string)) (shopView, error) {
	cl, c, err := f.ozonCabinet(id, base, hc)
	if err != nil {
		return shopView{}, err
	}
	from, to := ozonWindow(now)
	if stage == nil {
		stage = func(string) {}
	}
	fin := startFinance(ctx, cl, from, to, stage)
	posts, err := f.ozonPosts.get(ctx, cl, id, from, to, true) // «Загрузить» — всегда свежие
	if err != nil {
		return shopView{}, ozonErr(c.Name, err)
	}
	stage("posts")
	stock, err := cl.Stocks(ctx)
	if err != nil {
		return shopView{}, ozonErr(c.Name, err)
	}
	stage("stock")
	// ponytail: use the FBO snapshot only. FBS requires a separate source with equivalent quantities.
	// If Ozon refuses analytics, keep the rest of the shop and show unknown quantities.
	skus := markets.OzonFBOSKUs(posts, stock)
	transit, transitErr := cl.StockTransit(ctx, skus)
	fn := fin()
	l := shopLoad{Name: c.Name, From: from, To: to, Now: now, At: now, Posts: posts, Stock: stock, Transit: transit, Acc: fn.acc, Rets: fn.rets}
	l.TransitWhy = transitWarning(len(skus), len(transit), transitErr)
	if fn.accErr != nil { // причины — словами сразу: сохраненная загрузка их уже не разберет
		l.AccWhy = economyErr(c.Name, fn.accErr)
	}
	if fn.retErr != nil {
		l.RetWhy = returnsErr(c.Name, fn.retErr)
	}
	l = f.withHistory(id, l, fn)
	if fn.accErr != nil || fn.retErr != nil {
		// Не прочитались начисления или возвраты — в историю не пишем: дни без
		// них легли бы туда молча (ревью #618); прежняя история остается.
		v, err := f.shopFor(id, l, from, to)
		v.CostsErr = strings.TrimPrefix(v.CostsErr+"; история не обновлена на этом Маке: Ozon не отдал начисления или возвраты — загрузите еще раз", "; ")
		return v, err
	}
	f.shopLoads.put(id, l)
	if err := f.saveShopLoad(id, l); err != nil {
		v, verr := f.shopFor(id, l, from, to)
		v.CostsErr = strings.TrimPrefix(v.CostsErr+"; последняя загрузка не сохранена на этом Маке: "+err.Error(), "; ") // обе причины, а не одна (ревью #606)
		return v, verr
	}
	return f.shopFor(id, l, from, to)
}

// withHistory adds the saved history of cabinet id to the fresh load l: дни
// раньше 90-дневного окна Ozon остаются (#614). Старая загрузка с отказом в
// начислениях или возвратах не сливается — в ней дыра.
func (f *folderSettings) withHistory(id string, l shopLoad, fn finance) shopLoad {
	saved, ok := f.loadOf(id)
	if !ok || saved.AccWhy != "" || saved.RetWhy != "" {
		return l
	}
	h := markets.MergeShop(saved.history(), markets.ShopHistory{From: l.From, To: l.To, Posts: l.Posts, Acc: l.Acc, Rets: l.Rets,
		AccFailed: fn.accErr != nil, RetFailed: fn.retErr != nil})
	l.From, l.Posts, l.Acc, l.Rets, l.Gaps = h.From, h.Posts, h.Acc, h.Rets, h.Gaps
	return l
}

// shopLoad — история кабинета: Ozon отдает 90 дней, а каждая загрузка
// дописывается к сохраненной (#614), и «Магазин» за выбранные дни режется из
// нее без новых запросов к Ozon. Лежит рядом с настройками (shop/<id>.json):
// окно открывается ею, а не новой загрузкой (отзыв владельца 13.11). Поля
// открыты для JSON.
type shopLoad struct {
	Name           string
	From, To, Now  time.Time
	At             time.Time // когда загружено
	Posts          []markets.OzonPosting
	Stock          []markets.OzonStock
	TransitWhy     string                              `json:",omitempty"`
	Transit        map[string]markets.OzonStockTransit `json:",omitempty"`
	Acc            []markets.OzonAccrual               `json:"-"` // на диск — SavedAcc: у domain.Money поля закрыты
	SavedAcc       []savedAccrual                      `json:"Acc"`
	Rets           []markets.OzonReturn
	AccWhy, RetWhy string             // отказ в начислениях и возвратах словами; "" — прочитаны
	Gaps           []markets.DayRange // дни без данных: окно не загружалось дольше 90 дней
}

func transitWarning(requested, received int, err error) string {
	switch {
	case errors.Is(err, ozon.ErrUnauthorized):
		return ozon.ErrUnauthorized.Error()
	case errors.Is(err, ozon.ErrKeyDeactivated):
		return errOzonSellerKeyDeactivated.Error()
	case errors.Is(err, ozon.ErrForbidden):
		return "Ozon запретил доступ к данным в пути (403) — проверьте права аналитики Seller API."
	case errors.Is(err, ozon.ErrTooMany):
		return "Данные в пути получены частично. Повторите загрузку через минуту."
	case err != nil:
		if note := networkNote(err); note != "" {
			return note
		}
		return "Ozon не вернул все данные о товарах в пути. Проверьте подключение и повторите загрузку."
	case requested > 0 && received == 0:
		return "Ozon не вернул данные о товарах в пути для выбранных SKU. Прочерк не означает ноль."
	default:
		return ""
	}
}

// Keep undated postings from the latest load, excluding older merged history.
func (l shopLoad) recentPosts() []markets.OzonPosting {
	recent := markets.PostingsIn(l.Posts, lastDays(l), l.To)
	for _, post := range l.Posts {
		if post.At.IsZero() {
			recent = append(recent, post)
		}
	}
	return recent
}

func (l shopLoad) transitWarning(recent []markets.OzonPosting) string {
	if l.TransitWhy != "" {
		return l.TransitWhy
	}
	skus := markets.OzonFBOSKUs(recent, l.Stock)
	if len(l.Transit) == 0 && len(skus) > 0 {
		return "В сохраненном отчете нет данных о товарах в пути. Обновите магазин, чтобы получить их из Ozon."
	}
	complete := 0
	for _, sku := range skus {
		row := l.Transit[sku]
		if row.ToCustomer != nil && row.ToWarehouse != nil {
			complete++
		}
	}
	if complete < len(skus) {
		return fmt.Sprintf("Товары в пути: оба показателя есть для %d из %d SKU по FBO. Прочерк означает, что данных нет.", complete, len(skus))
	}
	return ""
}

// history is the load as a cabinet history for MergeShop.
func (l shopLoad) history() markets.ShopHistory {
	return markets.ShopHistory{From: l.From, To: l.To, Posts: l.Posts, Acc: l.Acc, Rets: l.Rets, Gaps: l.Gaps}
}

// shopLoadCache keeps the history of each cabinet in memory; на диске — shop/<id>.json.
type shopLoadCache struct {
	mu sync.Mutex
	m  map[string]shopLoad
}

func (c *shopLoadCache) put(id string, l shopLoad) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]shopLoad{}
	}
	c.m[id] = l
}

func (c *shopLoadCache) drop(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, id)
}

func (c *shopLoadCache) get(id string) (shopLoad, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.m[id]
	return l, ok
}

// MarketsOzonPeriod shows the loaded cabinet for days from..to (ГГГГ-ММ-ДД).
func (a *App) MarketsOzonPeriod(id, from, to string) (shopView, error) {
	return a.settings.ozonShopPeriod(id, from, to)
}

// ozonShopPeriod cuts the last load of cabinet id to days from..to.
func (f *folderSettings) ozonShopPeriod(id, from, to string) (shopView, error) {
	if _, _, err := f.ozonCabinet(id, "", nil); err != nil { // выключенный или удаленный кабинет из памяти не показываем (ревью #604)
		f.shopLoads.drop(id)
		return shopView{}, err
	}
	l, ok := f.loadOf(id)
	if !ok {
		return shopView{}, errors.New("сначала загрузите кабинет: «Загрузить из Ozon»")
	}
	day := func(s string) (time.Time, error) { return time.ParseInLocation("2006-01-02", s, l.From.Location()) }
	d1, err1 := day(from)
	d2, err2 := day(to)
	switch {
	case err1 != nil || err2 != nil:
		return shopView{}, fmt.Errorf("даты периода не прочитаны: %q – %q", from, to)
	case d2.Before(d1):
		return shopView{}, markets.ErrOzonPeriod
	case d1.Before(l.From) || d2.After(l.To):
		return shopView{}, fmt.Errorf("загружены дни %s – %s: выберите период внутри них", l.From.Format("02.01.2006"), l.To.Format("02.01.2006"))
	}
	return f.shopFor(id, l, d1, d2)
}

// lastDays is the first of Ozon's 90 days in history l: показ по умолчанию и
// пропажи — за них, средние в день не размываются старыми днями (ревью #618).
func lastDays(l shopLoad) time.Time {
	if d := l.To.AddDate(0, 0, 1-ozonDays); d.After(l.From) {
		return d
	}
	return l.From
}

// shopFor builds the shop of load l for days from..to; все дни окна — как загружено.
func (f *folderSettings) shopFor(id string, l shopLoad, from, to time.Time) (shopView, error) {
	whole := from.Equal(l.From) && to.Equal(l.To)
	posts, acc := l.Posts, l.Acc
	if !whole { // отправления без даты входят только во все дни
		posts, acc = markets.PostingsIn(posts, from, to), markets.AccrualsIn(acc, from, to)
	}
	rep, err := markets.OzonShop(posts, l.Stock, from, to)
	if err != nil {
		return shopView{}, err
	}
	v := shopViewOf(rep)
	recent := l.recentPosts()
	v.TransitWhy = l.transitWarning(recent)
	for i := range v.Products {
		row := &v.Products[i]
		// Cost storage and seller price lookups use the trimmed offer ID.
		row.Article = strings.TrimSpace(row.Article)
		transit := l.Transit[row.SKU]
		row.ToCustomer, row.ToWarehouse = transit.ToCustomer, transit.ToWarehouse
	}
	v.File, v.Path, v.Source = "Ozon · "+l.Name, id, "ozon"
	v.From, v.To, v.WindowFrom, v.WindowTo = from.Format(time.DateOnly), to.Format(time.DateOnly), l.From.Format(time.DateOnly), l.To.Format(time.DateOnly)
	v.LoadedAt = l.At.Format("02.01.2006 15:04")
	v.SnapshotAt = l.At
	for _, g := range l.Gaps {
		if !g.From.After(to) && !g.To.Before(from) {
			v.Gaps = append(v.Gaps, g.From.Format("02.01.2006")+" – "+g.To.Format("02.01.2006"))
		}
	}
	switch {
	case l.AccWhy != "": // товары остаются: отказ — только в финансах
		v.Economy = &economyView{Err: l.AccWhy}
		v.Losses = &lossesView{Err: "без начислений не проверить, начислена ли продажа: " + l.AccWhy}
	case l.RetWhy != "":
		v.Economy = economyOf(markets.OzonEconomy(acc))
		v.Losses = &lossesView{Err: l.RetWhy}
	default:
		v.Economy = economyOf(markets.OzonEconomy(acc))
		// Пропажи — всегда за последние 90 дней: они по возрасту (14 дней), и в
		// коротком периоде их не было бы никогда (ревью #604); а старые дни
		// истории дали бы ложные «не начислено» (ревью #618). Без даты — входят.
		v.Losses = lossesOf(markets.OzonLosses(recent, l.Acc, l.Rets, l.Now))
	}
	// Себестоимость видна и без начислений; испорченный costs.json — причина
	// словами, а не пустой «Магазин» (ревью #598).
	costs, err := f.costsOf(id)
	if err != nil {
		v.CostsErr = err.Error()
	}
	rowsWithMoney(&v, acc, costs)
	return v, nil
}

// MarketsOzonLast shows the cabinet's last load without asking Ozon.
func (a *App) MarketsOzonLast(id string) (shopView, error) { return a.settings.ozonShopLast(id) }

// ozonShopLast is the last load of cabinet id: из памяти или с диска;
// показ — последние 90 дней, вся история — кнопкой «всё с …» (ревью #618).
func (f *folderSettings) ozonShopLast(id string) (shopView, error) {
	if _, _, err := f.ozonCabinet(id, "", nil); err != nil {
		return shopView{}, err
	}
	l, ok := f.loadOf(id)
	if !ok {
		return shopView{}, errors.New("кабинет еще не загружался: «Загрузить из Ozon»")
	}
	return f.shopFor(id, l, lastDays(l), l.To)
}

// ozonLoadInfo — последний обмен кабинета для карточки «Подключений»: когда,
// сколько товаров, с какого дня. Без проверки ключа — у выключенного кабинета
// загрузка на диске остается (ревью #628); через мост — три поля, а не «Магазин».
type ozonLoadInfo struct {
	LoadedAt   string `json:"loadedAt"`
	Products   int    `json:"products"`
	WindowFrom string `json:"windowFrom"`
}

// MarketsOzonLoadInfo is the last load of cabinet id for its Connections card; не загружался — пусто.
func (a *App) MarketsOzonLoadInfo(id string) ozonLoadInfo { return a.settings.ozonLoadInfo(id) }

func (f *folderSettings) ozonLoadInfo(id string) ozonLoadInfo {
	l, ok := f.loadOf(id)
	if !ok {
		return ozonLoadInfo{}
	}
	v, err := f.shopFor(id, l, lastDays(l), l.To) // число товаров — как в «Магазине»
	if err != nil {
		return ozonLoadInfo{LoadedAt: l.At.Format("02.01.2006 15:04"), WindowFrom: l.From.Format(time.DateOnly)}
	}
	return ozonLoadInfo{LoadedAt: v.LoadedAt, Products: len(v.Products), WindowFrom: v.WindowFrom}
}

// savedAccrual — начисление на диске: сумма копейками.
type savedAccrual struct {
	Day     time.Time
	SKU     string
	Unit    string
	Kind    markets.AccrualKind
	TypeID  int
	Qty     int
	Kopecks int64
}

// loadOf returns the last load of cabinet id: из памяти, иначе с диска.
func (f *folderSettings) loadOf(id string) (shopLoad, bool) {
	if l, ok := f.shopLoads.get(id); ok {
		return l, true
	}
	b, err := os.ReadFile(f.shopLoadPath(id))
	if err != nil {
		return shopLoad{}, false
	}
	var l shopLoad
	if json.Unmarshal(b, &l) != nil || l.From.IsZero() {
		return shopLoad{}, false
	}
	for _, a := range l.SavedAcc {
		l.Acc = append(l.Acc, markets.OzonAccrual{Day: a.Day, SKU: a.SKU, Unit: a.Unit, Kind: a.Kind, TypeID: a.TypeID, Qty: a.Qty, Amount: domain.NewMoney(a.Kopecks)})
	}
	l.SavedAcc = nil
	f.shopLoads.put(id, l)
	return l, true
}

// shopLoadPath — shop/<id>.json рядом с config.json; id — из настроек окна.
func (f *folderSettings) shopLoadPath(id string) string {
	return filepath.Join(filepath.Dir(f.path), "shop", filepath.Base(id)+".json")
}

// saveShopLoad writes the load atomically: данные продавца — только этому
// пользователю Мака (0600), как costs.json.
// ponytail: история пишется и читается целиком; потолок — около 20 МБ в год на
// кабинет при ~40 отправлениях в день (замер 14.11: 4,4 МБ за 90 дней); путь —
// файлы по месяцам, дописывать только текущий.
func (f *folderSettings) saveShopLoad(id string, l shopLoad) error {
	l.SavedAcc = make([]savedAccrual, 0, len(l.Acc))
	for _, a := range l.Acc {
		l.SavedAcc = append(l.SavedAcc, savedAccrual{Day: a.Day, SKU: a.SKU, Unit: a.Unit, Kind: a.Kind, TypeID: a.TypeID, Qty: a.Qty, Kopecks: a.Amount.Kopecks()})
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	p := f.shopLoadPath(id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// dropShopLoad forgets the cabinet's last load: и в памяти, и на диске; нет
// файла — нечего стирать, другой отказ называется (ревью #606).
func (f *folderSettings) dropShopLoad(id string) error {
	f.shopLoads.drop(id)
	if err := os.Remove(f.shopLoadPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// finance — начисления и возвраты кабинета, у каждого своя ошибка: отказ в
// одном не прячет другое.
type finance struct {
	acc            []markets.OzonAccrual
	rets           []markets.OzonReturn
	accErr, retErr error
}

// startFinance reads accruals and returns in parallel, независимо от
// отправлений и друг от друга (ревью #594, #595); wait — дождаться обоих.
// Одна копия для окна и чата (ревью #597). done узнает о каждом прочитанном
// без ошибки списке («accruals», «returns»): отказу окно ✓ не рисует; nil — не сообщать.
func startFinance(ctx context.Context, cl ozon.Client, from, to time.Time, done func(string)) (wait func() finance) {
	if done == nil {
		done = func(string) {}
	}
	type accrued struct {
		acc []markets.OzonAccrual
		err error
	}
	type returned struct {
		rets []markets.OzonReturn
		err  error
	}
	accCh, retCh := make(chan accrued, 1), make(chan returned, 1)
	go func() {
		acc, err := cl.Accruals(ctx, from, to)
		if err == nil {
			done("accruals")
		}
		accCh <- accrued{acc, err}
	}()
	go func() {
		rets, err := cl.Returns(ctx, from, to)
		if err == nil {
			done("returns")
		}
		retCh <- returned{rets, err}
	}()
	return func() finance {
		a, r := <-accCh, <-retCh
		return finance{acc: a.acc, accErr: a.err, rets: r.rets, retErr: r.err}
	}
}

// returnsErr names a refusal of the returns list (ревью #595: не словами начислений).
func returnsErr(name string, err error) string {
	switch {
	case errors.Is(err, ozon.ErrKeyDeactivated):
		return errOzonSellerKeyDeactivated.Error()
	case errors.Is(err, ozon.ErrForbidden):
		return fmt.Sprintf("кабинет «%s»: Ozon запретил доступ к возвратам (403) — проверьте права на чтение возвратов (Ozon Seller → Настройки → Seller API)", name)
	case errors.Is(err, ozon.ErrTooBig):
		return fmt.Sprintf("кабинет «%s»: возвратов за 90 дней слишком много страниц — такой кабинет окно пока не читает", name)
	}
	return "возвраты не загрузились: " + ozonErr(name, err).Error()
}

// lossesOf turns the losses into the window's rows.
func lossesOf(ls []markets.ShopLoss) *lossesView {
	v := &lossesView{Rows: []lossRow{}}
	for _, l := range ls {
		r := lossRow{Kind: string(l.Kind), Posting: l.Posting, SKU: l.SKU, Name: l.Name, Price: l.Price}
		if !l.Since.IsZero() {
			r.Since = l.Since.Format("02.01.2006") // без даты статуса — без дня, а не «01.01.0001» (ревью #595)
		}
		v.Rows = append(v.Rows, r)
	}
	return v
}

// economyErr adds the finance role to the access hint for accruals (review #594).
func economyErr(name string, err error) string {
	switch {
	case errors.Is(err, ozon.ErrKeyDeactivated):
		return errOzonSellerKeyDeactivated.Error()
	case errors.Is(err, ozon.ErrForbidden):
		return fmt.Sprintf("кабинет «%s»: Ozon запретил доступ к начислениям (403) — проверьте роль «Финансы» (Ozon Seller → Настройки → Seller API)", name)
	case errors.Is(err, ozon.ErrTooBig):
		return fmt.Sprintf("кабинет «%s»: начислений за один день слишком много страниц — такой кабинет окно пока не читает", name)
	}
	return ozonErr(name, err).Error()
}

// economyOf turns the economy into rubles for the window.
func economyOf(e markets.ShopEconomy) *economyView {
	rub := func(m domain.Money) float64 { return float64(m.Kopecks()) / 100 }
	return &economyView{Sales: rub(e.Sales), Commission: rub(e.Commission), Delivery: rub(e.Delivery), Promotion: rub(e.Promotion),
		Partners: rub(e.Partners), Other: rub(e.Other), Total: rub(e.Total)}
}

var errOzonSellerKeyDeactivated = errors.New("ключ Ozon Seller деактивирован (403) — создайте новый ключ в кабинете Ozon и нажмите «Заменить ключ» в «Настройки → Подключения»")

// ozonErr names an Ozon refusal in words.
func ozonErr(name string, err error) error {
	switch {
	case errors.Is(err, ozon.ErrRedirect):
		return ozon.ErrRedirect
	case errors.Is(err, ozon.ErrInsecureURL):
		return ozon.ErrInsecureURL
	case errors.Is(err, ozon.ErrCurrency):
		return ozon.ErrCurrency
	case errors.Is(err, ozon.ErrKeyDeactivated):
		return errOzonSellerKeyDeactivated
	case errors.Is(err, ozon.ErrForbidden):
		return ozon.ErrForbidden
	case errors.Is(err, ozon.ErrUnauthorized):
		return fmt.Errorf("кабинет «%s»: Ozon не принял Client-Id или ключ — проверьте их или выпустите ключ заново", name)
	case errors.Is(err, ozon.ErrTooMany):
		return errors.New("запросы слишком частые, Ozon просит подождать — загрузите снова через минуту")
	case errors.Is(err, ozon.ErrTooBig):
		return fmt.Errorf("кабинет «%s» слишком большой для одного чтения (больше 50 000 отправлений одной схемы за 90 дней или 500 000 карточек) — такой окно пока не читает", name)
	}
	if note := networkNote(err); note != "" {
		return fmt.Errorf("кабинет «%s»: %s", name, note)
	}
	return fmt.Errorf("кабинет «%s»: не удалось получить корректный ответ Ozon", name)
}

// adviceOf turns the domain's advice into the window's rows.
func adviceOf(ps []*domain.ShopProduct) []shopAdvice {
	out := []shopAdvice{}
	for _, a := range domain.AdviseShop(ps) {
		out = append(out, shopAdvice{Kind: string(a.Kind), SKUs: a.SKUs, Units: a.Units})
	}
	return out
}

// ozonPostTTL — сколько отправления кабинета живут в памяти окна: формула,
// модель и чат за один разговор не читают кабинет заново (ревью #592).
// ponytail: память процесса, без сброса по событию; потолок — заказ за последние
// 10 минут не виден в прогнозе; путь — история кабинета на Маке (#580, 3b).
const ozonPostTTL = 10 * time.Minute

// ozonPostCache keeps the last postings of each cabinet.
type ozonPostCache struct {
	mu sync.Mutex
	m  map[string]ozonPostEntry
}

type ozonPostEntry struct {
	from, to time.Time
	at       time.Time
	posts    []markets.OzonPosting
}

// get returns the postings of cabinet id for [from, to]; fresh — мимо памяти.
func (c *ozonPostCache) get(ctx context.Context, cl ozon.Client, id string, from, to time.Time, fresh bool) ([]markets.OzonPosting, error) {
	c.mu.Lock()
	e, ok := c.m[id]
	c.mu.Unlock()
	if ok && !fresh && e.from.Equal(from) && e.to.Equal(to) && time.Since(e.at) < ozonPostTTL {
		return e.posts, nil
	}
	posts, err := cl.Postings(ctx, from, to)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]ozonPostEntry{}
	}
	c.m[id] = ozonPostEntry{from: from, to: to, at: time.Now(), posts: posts}
	c.mu.Unlock()
	return posts, nil
}

// errNoSKUs — выбор товаров есть, но пустой: это не «весь кабинет».
var errNoSKUs = errors.New("товары кабинета не выбраны")

// ozonOwn parses own sales «ozon:<id>» or «ozon:<id>#SKU,SKU» — выбранные товары
// едут в источнике, чтобы «Прогноз» и «План» считали по одному выбору.
func ozonOwn(own string) (id string, skus []string, ok bool, err error) {
	rest, ok := strings.CutPrefix(own, "ozon:")
	if !ok {
		return "", nil, false, nil
	}
	id, list, picked := strings.Cut(rest, "#")
	if !picked {
		return id, nil, true, nil
	}
	for sku := range strings.SplitSeq(list, ",") {
		if sku = strings.TrimSpace(sku); sku != "" && !slices.Contains(skus, sku) {
			skus = append(skus, sku)
		}
	}
	if len(skus) == 0 {
		return id, nil, true, errNoSKUs
	}
	return id, skus, true, nil
}

// ownSeries reads own orders: файл или «ozon:<id>» — заказы кабинета по дням
// за 90 дней до вчера, включая отмены.
func (f *folderSettings) ownSeries(ctx context.Context, base string, hc *http.Client, own string, today time.Time) (domain.DailySales, forecastFile, error) {
	id, skus, ok, err := ozonOwn(own)
	if err != nil {
		return domain.DailySales{}, forecastFile{}, err
	}
	if !ok {
		return readSales(own, "свои продажи")
	}
	cl, c, err := f.ozonCabinet(id, base, hc)
	if err != nil {
		return domain.DailySales{}, forecastFile{}, err
	}
	from, to := ozonWindow(today)
	posts, err := f.ozonPosts.get(ctx, cl, id, from, to, false)
	if err != nil {
		return domain.DailySales{}, forecastFile{}, ozonErr(c.Name, err)
	}
	s, undated, err := markets.OzonDaily(markets.OzonOnly(posts, skus), from, to, today.Location())
	if err != nil {
		return domain.DailySales{}, forecastFile{}, err
	}
	return s, forecastFile{File: "Ozon · " + c.Name, Format: "ozon", Products: len(skus), Days: len(s.Days()), Undated: undated,
		From: from.Format("02.01.2006"), To: to.Format("02.01.2006")}, nil
}

// forecastInputs reads the three series: две ниши файлами и свои — файлом или из кабинета.
func (f *folderSettings) forecastInputs(ctx context.Context, base string, hc *http.Client, last, now, own string, today time.Time) ([3]domain.DailySales, []forecastFile, error) {
	var series [3]domain.DailySales
	niche, files, err := f.nicheSeries(ctx, hc, last, now, today)
	if err != nil {
		return series, nil, err
	}
	series[0], series[1] = niche[0], niche[1]
	s, info, err := f.ownSeries(ctx, base, hc, own, today)
	if err != nil {
		return series, nil, err
	}
	series[2] = s
	return series, append(files, info), nil
}

// forecast is the formula's forecast from any source of own orders.
func (f *folderSettings) forecast(ctx context.Context, base string, hc *http.Client, last, now, own string, today time.Time) (forecastView, error) {
	series, files, err := f.forecastInputs(ctx, base, hc, last, now, own, today)
	if err != nil {
		return forecastView{}, err
	}
	return forecastOf(series, files)
}

// SetOzonShare allows or forbids giving the data of connection id (кабинет
// Ozon, Яндекс Маркет или MPStats) to the chat model.
func (f *folderSettings) SetOzonShare(id string, on bool) error {
	found := false
	err := f.updateConfig(func(cfg *desktopconfig.Config) {
		for i, c := range cfg.Connections {
			if c.ID == id && (c.Kind == desktopconfig.ConnOzon || c.Kind == desktopconfig.ConnMPStats || c.Kind == desktopconfig.ConnYandexMarket) {
				cfg.Connections[i].Share, found = on, true
			}
		}
	})
	if err == nil && !found {
		return errors.New("Магазин или MPStats не найден в «Подключениях»")
	}
	return err
}
