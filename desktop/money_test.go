package main

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

func gatewayPrices(t *testing.T) func(context.Context) (domain.ModelCatalog, error) {
	t.Helper()
	p, err := domain.ParseModelPricePerMillion("2", "10")
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Prices: map[string]domain.ModelPrice{"anthropic/claude-sonnet-5.5": p}}, nil
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// «Деньги» (#493): цена — своя правка, иначе шлюз; модель без цены считается
// отдельно, а не бесплатной; лимит месяца — в настройках окна.
func TestChat_Money(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	rec := &callsRec{}
	d.calls = rec
	d.prices = gatewayPrices(t)
	now := d.now()
	a, _ := domain.NewModelCall(now.Add(-time.Hour), domain.CallSearch, "anthropic/claude-sonnet-5.5", 1_000_000, 0, true, time.Second, time.Second, false)
	b, _ := domain.NewModelCall(now.Add(-time.Hour), domain.CallAnswer, "qwen3", 9000, 900, true, time.Second, time.Second, false)
	rec.calls = []domain.ModelCall{a.WithRoute(domain.GatewayRoute), b}

	v, err := d.StatsMoney()
	if err != nil {
		t.Fatal(err)
	}
	if !near(v.Spent, 2) || v.Unpriced != 1 || v.Month != "2026-11" || v.DaysInMonth != 30 || v.Limit != "" {
		t.Fatalf("месяц = %+v", v)
	}
	if m := v.Models[0]; m.ID != "anthropic/claude-sonnet-5.5" || m.Source != "шлюз" || m.In != "2" || m.Out != "10" || !near(m.Cost, 2) {
		t.Fatalf("модель = %+v", m)
	}
	if p := v.Purposes[0]; p.ID != "search" || p.Title != "Поиск моделью" {
		t.Fatalf("назначение = %+v", p)
	}

	// Своя цена главнее шлюза; пустая — снова цена шлюза.
	if err := d.SetModelPrice("qwen3", "0", "0"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetModelPrice(priceKey("anthropic/claude-sonnet-5.5", domain.GatewayRoute), "1", "5"); err != nil {
		t.Fatal(err)
	}
	v, _ = d.StatsMoney()
	if !near(v.Spent, 1) || v.Unpriced != 0 {
		t.Fatalf("со своими ценами = %+v", v)
	}
	if err := d.SetModelPrice(priceKey("anthropic/claude-sonnet-5.5", domain.GatewayRoute), "", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ = d.StatsMoney(); !near(v.Spent, 2) {
		t.Fatalf("после снятия своей цены = %v", v.Spent)
	}
	if err := d.SetModelPrice("qwen3", "дешево", "0"); !errors.Is(err, domain.ErrInvalidModelPrice) {
		t.Fatalf("испорченная цена: %v", err)
	}

	if err := d.SetSpendLimit("20"); err != nil {
		t.Fatal(err)
	}
	if v, _ = d.StatsMoney(); v.Limit != "20" {
		t.Fatalf("лимит = %q", v.Limit)
	}
	for _, bad := range []string{"-1", "NaN", "0x10", "1e3", "Inf", "1.2.3"} {
		if err := d.SetSpendLimit(bad); err == nil {
			t.Fatalf("лимит %q принят", bad)
		}
	}
	if err := d.SetSpendLimit("12,5"); err != nil {
		t.Fatalf("12,5: %v", err)
	}
	if err := d.SetSpendLimit(""); err != nil {
		t.Fatal(err)
	}
	if v, _ = d.StatsMoney(); v.Limit != "" {
		t.Fatalf("лимит не снят: %q", v.Limit)
	}
}

// Шлюз не ответил — «Деньги» открываются по своим ценам и говорят почему.
func TestChat_Money_gatewayDown(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	d.calls = &callsRec{}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{}, errors.New("шлюз не ответил")
	}
	v, err := d.StatsMoney()
	if err != nil || v.PriceNote == "" {
		t.Fatalf("v=%+v err=%v", v, err)
	}
}

// Модель, у которой за месяц только вызовы без счета (облачная речь), цену не
// получает: своя цена ничего бы не поменяла, поле ввода было бы обманом.
func TestChat_Money_uncountedOnlyModelIsNotPriceable(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	rec := &callsRec{}
	d.calls = rec
	d.prices = gatewayPrices(t)
	c, _ := domain.NewModelCall(d.now().Add(-time.Hour), domain.CallListen, "openai/gpt-4o-mini-transcribe", 0, 0, false, time.Second, time.Second, false)
	a, _ := domain.NewModelCall(d.now().Add(-time.Hour), domain.CallSearch, "anthropic/claude-sonnet-5.5", 1000, 0, true, time.Second, time.Second, false)
	rec.calls = []domain.ModelCall{c, a}
	v, err := d.StatsMoney()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range v.Models {
		if want := m.ID == "anthropic/claude-sonnet-5.5"; m.Priceable != want {
			t.Fatalf("%s: priceable=%v", m.ID, m.Priceable)
		}
	}
}

// Облачная речь со счетом шлюза в деньгах (ревью #507): цена вызова уже
// известна — расход виден, а поля своей цены нет, она ничего бы не поменяла.
func TestChat_Money_billedModelShowsCostNotPriceInputs(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	rec := &callsRec{}
	d.calls = rec
	d.prices = gatewayPrices(t)
	b, _ := domain.NewBilledModelCall(d.now().Add(-time.Hour), domain.CallListen, "openai/gpt-4o-mini-transcribe", 96_250_000, time.Second, false)
	rec.calls = []domain.ModelCall{b}
	v, err := d.StatsMoney()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Models) != 1 || v.Models[0].Priceable || !v.Models[0].Priced || v.Models[0].Cost <= 0 {
		t.Fatalf("модели %+v", v.Models)
	}
}

// «Деньги» по чатам (#541): вызовы ответа и разбора пишутся с id чата, список
// идет от дорогих к дешевым с названием чата и долей расхода месяца; удаленный
// чат остается в расходе под общим названием, а вызов вне чата в список не входит.
func TestChat_MoneyByChat(t *testing.T) {
	d, m, _, _ := newTestChatDesk(t)
	rec := &callsRec{}
	d.calls = rec
	m.usage = chat.Usage{In: 1_000_000, Counted: true}
	if err := d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: "qwen3", MemoryOff: true}, ""); err != nil {
		t.Fatal(err)
	}
	if err := d.SetModelPrice(priceKey("qwen3", domain.CustomRoute), "1", "0"); err != nil {
		t.Fatal(err)
	}
	a, err := d.Ask(askReq{Question: "первый чат"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := d.Ask(askReq{Question: "второй чат"})
	if _, err := d.Ask(askReq{ID: b.ID, Question: "еще вопрос"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.calls {
		if c.Chat() != a.ID && c.Chat() != b.ID {
			t.Fatalf("вызов без чата: %+v", c)
		}
	}
	v, err := d.StatsMoney()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Chats) != 2 {
		t.Fatalf("чатов %d: %+v", len(v.Chats), v.Chats)
	}
	if x := v.Chats[0]; x.ID != b.ID || x.Title != "второй чат" || !near(x.Cost, 2) || x.Calls != 2 || !near(x.Share, 2.0/3) {
		t.Errorf("первый = %+v", x)
	}
	if x := v.Chats[1]; x.ID != a.ID || x.Title != "первый чат" || !near(x.Cost, 1) || !near(x.Share, 1.0/3) {
		t.Errorf("второй = %+v", x)
	}
	if err := d.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	v, _ = d.StatsMoney()
	if x := v.Chats[1]; x.ID != a.ID || x.Title != "Удаленный чат" {
		t.Errorf("удаленный = %+v", x)
	}
}

func TestMoneyLegacyRoute(t *testing.T) {
	const short, id = "demo", "vendor/demo"
	gateway := price(t, "1", "2")
	own := price(t, "3", "4")
	book := newModelBook(domain.ModelCatalog{Prices: map[string]domain.ModelPrice{id: gateway}}, nil)
	now := time.Now()
	for _, route := range []domain.ModelRoute{"", "unknown"} {
		for _, model := range []string{short, id} {
			c := call(t, now, model).WithRoute(route)
			if raw, cost := book.ReportingModel(c), book.Estimate(c); raw != model || cost.Source != usage.CostUnknown {
				t.Errorf("route %q model %q: %q %+v", route, model, raw, cost)
			}
		}
	}
	book = newModelBook(book.gateway, map[string]domain.ModelPrice{short: own})
	c := call(t, now, short)
	if id, cost := book.ReportingModel(c), book.Estimate(c); id != short || cost.Source != usage.CostOwn || cost.Pico != own.Cost(c.In(), c.Out()) {
		t.Errorf("legacy own price: %q %+v", id, cost)
	}
}

func TestMoneyShortPriceConflict(t *testing.T) {
	const short, id = "demo", "vendor/demo"
	d, _, _, _ := newTestChatDesk(t)
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Prices: map[string]domain.ModelPrice{id: price(t, "1", "2")}}, nil
	}
	d.settings.cfg.Chat.Model = id
	d.calls = &callsRec{calls: []domain.ModelCall{
		call(t, d.now(), short).WithRoute(domain.GatewayRoute),
		call(t, d.now(), short).WithRoute(domain.CustomRoute),
	}}
	if err := d.SetModelPrice(short, "9", "9"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetModelPrice(priceKey(short, domain.CustomRoute), "3", "4"); err != nil {
		t.Fatal(err)
	}
	v, err := d.StatsMoney()
	if err != nil || !near(v.Spent, 70e-6) || len(v.Models) != 2 || v.Models[0].PriceKey != priceKey(short, domain.CustomRoute) ||
		v.Models[1].PriceKey != priceKey(id, domain.GatewayRoute) || v.Models[1].Source != "шлюз" || v.PriceNote == "" {
		t.Fatalf("short price conflict: %+v, %v", v, err)
	}
	picker, err := d.Models()
	if err != nil || len(picker.Recent) == 0 || picker.Recent[0].Own || picker.Recent[0].In != "1" {
		t.Fatalf("picker inherited local price: %+v, %v", picker, err)
	}
	if err := d.SetModelPrice(v.Models[1].PriceKey, "5", "6"); err != nil {
		t.Fatal(err)
	}
	v, err = d.StatsMoney()
	if err != nil || !near(v.Spent, 130e-6) || v.Models[0].PriceKey != priceKey(id, domain.GatewayRoute) || v.Models[0].Source != "своя" || v.Models[1].PriceKey != priceKey(short, domain.CustomRoute) {
		t.Fatalf("explicit pricing: %+v, %v", v, err)
	}
}

func TestMoneyGatewayHistoryFromDisk(t *testing.T) {
	const id = "vendor/demo"
	d, _, _, _ := newTestChatDesk(t)
	cache := filepath.Join(filepath.Dir(d.dir), "prices.json")
	if err := os.WriteFile(cache, []byte(`{"fetchedAt":"2020-01-01T00:00:00Z","prices":{"vendor/demo":{"input":"0.000001","output":"0.000002"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		t.Fatal("catalog refresh from a custom address")
		return domain.ModelCatalog{}, nil
	}
	if err := d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: id}, ""); err != nil {
		t.Fatal(err)
	}
	d.calls = &callsRec{calls: []domain.ModelCall{
		call(t, d.now(), id).WithRoute(domain.GatewayRoute),
		call(t, d.now(), id).WithRoute(domain.CustomRoute),
		call(t, d.now(), id),
	}}
	v, err := d.StatsMoney()
	if err != nil || !near(v.Spent, 20e-6) || v.Unpriced != 2 || len(v.Models) != 3 ||
		v.Models[0].Source != "шлюз" || v.Models[1].Source != "" || v.Models[2].Source != "" {
		t.Fatalf("gateway cache or route separation: %+v, %v", v, err)
	}
}

func TestMoneySeparateRateKeys(t *testing.T) {
	const id = "vendor/demo"
	d, _, _, _ := newTestChatDesk(t)
	d.prices = gatewayPrices(t)
	d.calls = &callsRec{calls: []domain.ModelCall{
		call(t, d.now(), id).WithRoute(domain.GatewayRoute),
		call(t, d.now(), id).WithRoute(domain.CustomRoute),
	}}
	if err := d.SetModelPrice(priceKey(id, domain.GatewayRoute), "1", "2"); err != nil {
		t.Fatal(err)
	}
	v, err := d.StatsMoney()
	if err != nil || len(v.Models) != 2 || v.Unpriced != 1 || v.Models[1].PriceKey == id || v.Models[1].PriceKey == "" || v.Models[1].In != "" {
		t.Fatalf("private model inherited gateway ID rate: %+v %v", v, err)
	}
	if err := d.SetModelPrice(v.Models[1].PriceKey, "3", "4"); err != nil {
		t.Fatal(err)
	}
	v, err = d.StatsMoney()
	if err != nil || !near(v.Spent, 70e-6) || v.Models[0].In != "3" || v.Models[1].In != "1" {
		t.Fatalf("separate saved rates: %+v %v", v, err)
	}
}

func TestMoneyLegacyRateWithSlashStaysUnscoped(t *testing.T) {
	const id = "vendor/demo"
	d, _, _, _ := newTestChatDesk(t)
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Prices: map[string]domain.ModelPrice{id: price(t, "1", "2")}}, nil
	}
	d.calls = &callsRec{calls: []domain.ModelCall{
		call(t, d.now(), id).WithRoute(domain.GatewayRoute),
		call(t, d.now(), id).WithRoute(domain.CustomRoute),
		call(t, d.now(), id),
	}}
	if err := d.SetModelPrice(id, "3", "4"); err != nil {
		t.Fatal(err)
	}
	assertRates := func(want map[domain.ModelRoute]string) {
		t.Helper()
		v, err := d.StatsMoney()
		if err != nil || len(v.Models) != len(want) {
			t.Fatalf("rates: %+v, %v", v, err)
		}
		for _, m := range v.Models {
			if m.PriceKey != priceKey(id, m.Route) || m.In != want[m.Route] {
				t.Errorf("route %q: %+v, want %q", m.Route, m, want[m.Route])
			}
		}
	}
	assertRates(map[domain.ModelRoute]string{domain.GatewayRoute: "1", domain.CustomRoute: "", "": "3"})
	if err := d.SetModelPrice(priceKey(id, domain.CustomRoute), "8", "9"); err != nil {
		t.Fatal(err)
	}
	assertRates(map[domain.ModelRoute]string{domain.GatewayRoute: "1", domain.CustomRoute: "8", "": "3"})
	if err := d.SetModelPrice(priceKey(id, ""), "5", "6"); err != nil {
		t.Fatal(err)
	}
	assertRates(map[domain.ModelRoute]string{domain.GatewayRoute: "1", domain.CustomRoute: "8", "": "5"})
	if err := d.SetModelPrice(priceKey(id, ""), "", ""); err != nil {
		t.Fatal(err)
	}
	assertRates(map[domain.ModelRoute]string{domain.GatewayRoute: "1", domain.CustomRoute: "8", "": ""})
}
