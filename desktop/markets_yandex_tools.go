package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/yandexmarket"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

const yandexTool = "yandex_market_summary"

type yandexExtra struct {
	cabinets func() []desktopconfig.Connection
	now      func() time.Time
	load     func(context.Context, desktopconfig.Connection, string, string) (yandexmarket.ShopView, error)
}

type yandexArgs struct {
	Cabinet string `json:"cabinet"`
	Days    int    `json:"days"`
	SKU     string `json:"sku"`
}

func sharedYandex(cfg desktopconfig.Config, only []string) []desktopconfig.Connection {
	var out []desktopconfig.Connection
	for _, c := range cfg.Connections {
		if c.Kind == desktopconfig.ConnYandexMarket && c.Enabled && c.Share &&
			(len(only) == 0 || slices.Contains(only, c.ID)) {
			out = append(out, c)
		}
	}
	return out
}

func yandexExtras(s *folderSettings, now func() time.Time, only []string) []chat.Extra {
	cabinets := func() []desktopconfig.Connection { return sharedYandex(s.snapshot().cfg, only) }
	if len(cabinets()) == 0 {
		return nil
	}
	return []chat.Extra{yandexExtra{cabinets: cabinets, now: now, load: s.readYandexMarket}}
}

func (yandexExtra) Prompt() string {
	return "Для заказов и остатков Яндекс Маркета используй yandex_market_summary. Инструменты shop_* относятся к Ozon. Если площадка не указана и доступны обе, уточни ее. Доставленные заказы не равны выручке. Остатки относятся к моменту запроса, а не к указанному периоду заказов."
}

func (yandexExtra) Tools() []chat.Tool {
	return []chat.Tool{{
		Name: yandexTool, Description: "Сводка заказов и доступные остатки выбранного магазина Яндекс Маркета. Не возвращает доходы и данные покупателей.",
		Parameters: []byte(`{"type":"object","properties":{"cabinet":{"type":"string","description":"Имя магазина Яндекс Маркета"},"days":{"type":"integer","minimum":1,"maximum":30,"description":"Число календарных дней включая сегодня, по умолчанию 7"},"sku":{"type":"string","description":"Точный SKU для фильтра остатков"}}}`),
	}}
}

func (x yandexExtra) Describe(name string, args []byte) (chat.Use, bool) {
	if name != yandexTool {
		return chat.Use{}, false
	}
	var a yandexArgs
	_ = json.Unmarshal(args, &a)
	u := chat.Use{Kind: chat.UseConnection, Name: "Яндекс Маркет", What: "заказы и остатки"}
	if c, err := pickCabinet(x.cabinets(), a.Cabinet); err == nil {
		u.ID, u.Name = c.ID, "Яндекс Маркет «"+c.Name+"»"
	}
	return u, true
}

func (x yandexExtra) Exec(ctx context.Context, name string, args []byte) (string, bool) {
	if name != yandexTool {
		return "", false
	}
	a := yandexArgs{Days: 7}
	if len(args) > 0 && json.Unmarshal(args, &a) != nil {
		return "Не удалось разобрать запрос Яндекс Маркета", true
	}
	if a.Days < 1 || a.Days > 30 {
		return "Укажите период от 1 до 30 календарных дней", true
	}
	c, err := pickCabinet(x.cabinets(), a.Cabinet)
	if err != nil {
		return err.Error(), true
	}
	today := x.now().In(time.FixedZone("MSK", 3*60*60))
	from, to := today.AddDate(0, 0, 1-a.Days).Format(time.DateOnly), today.Format(time.DateOnly)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	view, err := x.load(ctx, c, from, to)
	if err != nil {
		return "Яндекс Маркет: " + err.Error(), true
	}
	if !slices.ContainsFunc(x.cabinets(), func(allowed desktopconfig.Connection) bool { return allowed.ID == c.ID }) {
		return "Данные магазина не отправлены: разрешение для чата было отозвано", true
	}
	return yandexSummary(c.Name, from, to, strings.TrimSpace(a.SKU), view), true
}

func yandexSummary(name, from, to, sku string, v yandexmarket.ShopView) string {
	const limit = 25
	counts := map[string]int{}
	for _, order := range v.Orders {
		counts[order.Status]++
	}
	rows := make([]yandexmarket.Stock, 0, min(limit, len(v.Stocks)))
	matched := 0
	for _, row := range v.Stocks {
		if sku == "" || strings.EqualFold(sku, row.SKU) {
			matched++
			if len(rows) < limit {
				rows = append(rows, row)
			}
		}
	}
	data, err := json.Marshal(map[string]any{
		"площадка": "Яндекс Маркет", "магазин": name, "с": from, "по": to, "заказовПоСтатусам": counts,
		"запрошенныйSKU": sku, "найденоСтрокОстатков": matched, "строкиОстатков": rows,
		"ограничение": fmt.Sprintf("показано до %d строк остатков; остатки на момент запроса, null означает нет данных", limit),
	})
	if err != nil {
		return "Не удалось собрать сводку Яндекс Маркета"
	}
	return string(data)
}
