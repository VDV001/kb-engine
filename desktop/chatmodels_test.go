package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

func call(t *testing.T, at time.Time, model string) domain.ModelCall {
	t.Helper()
	c, err := domain.NewModelCall(at, domain.CallAnswer, model, 10, 5, true, time.Second, 2*time.Second, false)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func price(t *testing.T, in, out string) domain.ModelPrice {
	t.Helper()
	p, err := domain.ParseModelPricePerMillion(in, out)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestModelChoices(t *testing.T) {
	day := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
	calls := []domain.ModelCall{
		call(t, day, "anthropic/claude-sonnet-5.5"),
		call(t, day.Add(time.Hour), "anthropic/claude-haiku-5.5"),
		call(t, day.Add(2*time.Hour), "openai/gpt-5-mini"),
		call(t, day.Add(3*time.Hour), "anthropic/claude-haiku-5.5"),
		call(t, day.Add(4*time.Hour), "google/gemini-3-flash"),
	}
	gw := map[string]domain.ModelPrice{
		"anthropic/claude-haiku-5.5":  price(t, "1", "5"),
		"anthropic/claude-sonnet-5.5": price(t, "3", "15"),
		"openai/gpt-5-mini":           price(t, "0.25", "2"),
	}
	own := map[string]domain.ModelPrice{priceKey("anthropic/claude-haiku-5.5", domain.GatewayRoute): price(t, "0.8", "4")}

	v := modelChoices("anthropic/claude-haiku-5.5", pricesURL, calls, newModelBook(domain.ModelCatalog{Prices: gw}, own))
	if v.Current != "anthropic/claude-haiku-5.5" || !v.Gateway {
		t.Errorf("current = %q, gateway = %v", v.Current, v.Gateway)
	}
	recent := []string{}
	for _, m := range v.Recent {
		recent = append(recent, m.ID)
	}
	// Текущая первой, дальше по времени вызова, без повторов, всего не больше трех.
	if want := []string{"anthropic/claude-haiku-5.5", "google/gemini-3-flash", "openai/gpt-5-mini"}; !slices.Equal(recent, want) {
		t.Errorf("recent = %v, want %v", recent, want)
	}
	all := []string{}
	for _, m := range v.All {
		all = append(all, m.ID)
	}
	if !slices.IsSorted(all) || !slices.Contains(all, "anthropic/claude-sonnet-5.5") || !slices.Contains(all, "google/gemini-3-flash") {
		t.Errorf("all = %v, want sorted, gateway and used models", all)
	}
	for _, m := range v.All {
		switch m.ID {
		case "anthropic/claude-haiku-5.5":
			if m.In != "0.8" || m.Out != "4" || !m.Own {
				t.Errorf("own price first: %+v", m)
			}
		case "openai/gpt-5-mini":
			if m.In != "0.25" || m.Out != "2" {
				t.Errorf("gateway price: %+v", m)
			}
		case "google/gemini-3-flash":
			if m.In != "" || m.Out != "" {
				t.Errorf("unknown price must stay empty: %+v", m)
			}
		}
	}

	// Журнала еще нет: текущая модель все равно сверху, а не среди сотен.
	fresh := modelChoices("anthropic/claude-sonnet-5.5", pricesURL, nil, newModelBook(domain.ModelCatalog{Prices: gw}, nil))
	if len(fresh.Recent) != 1 || fresh.Recent[0].ID != "anthropic/claude-sonnet-5.5" || fresh.Recent[0].In != "3" {
		t.Errorf("recent without journal = %+v, want the current model with its price", fresh.Recent)
	}
	// Текущая, которой давно не пользовались, — первой, последних всего три.
	old := modelChoices("anthropic/claude-sonnet-5.5", pricesURL, calls[1:], newModelBook(domain.ModelCatalog{Prices: gw}, nil))
	if len(old.Recent) != 3 || old.Recent[0].ID != "anthropic/claude-sonnet-5.5" {
		t.Errorf("recent = %+v, want current first and three in all", old.Recent)
	}

	// Не шлюз Vercel: его список моделей к этому адресу не относится.
	local := modelChoices("llama3.2", "http://127.0.0.1:11434/v1", calls, newModelBook(domain.ModelCatalog{Prices: gw}, nil))
	if local.Gateway {
		t.Error("local address treated as the gateway")
	}
	for _, m := range local.All {
		if m.ID == "anthropic/claude-sonnet-5.5" && m.In == "" {
			continue
		}
		if _, used := gw[m.ID]; used && !slices.ContainsFunc(calls, func(c domain.ModelCall) bool { return c.Model() == m.ID }) {
			t.Errorf("gateway-only model %q offered for a local address", m.ID)
		}
	}
	if !slices.ContainsFunc(local.All, func(m modelChoice) bool { return m.ID == "llama3.2" }) {
		t.Error("current model missing from the list")
	}
}

func TestSetChatModel(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	before := d.Settings()
	if err := d.SetModel("  openai/gpt-5-mini "); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	after := d.Settings()
	if after.Model != "openai/gpt-5-mini" {
		t.Errorf("model = %q", after.Model)
	}
	if after.URL != before.URL || after.Chat.Mode != before.Chat.Mode || after.Voice != before.Voice {
		t.Errorf("other settings changed: before %+v, after %+v", before, after)
	}
	if err := d.SetModel("   "); err == nil {
		t.Error("empty model saved")
	}
}

func TestModelChoicesUsePricesFromCurrentRoute(t *testing.T) {
	p := price(t, "1", "2")
	book := newModelBook(domain.ModelCatalog{}, map[string]domain.ModelPrice{
		"legacy-local": p, "vendor/legacy": p,
		priceKey("local/demo", domain.CustomRoute):    p,
		priceKey("gateway-demo", domain.GatewayRoute): p,
		priceKey("unknown-demo", ""):                  p,
	})
	for url, want := range map[string][]string{
		pricesURL:                   {"current", "gateway-demo"},
		"http://127.0.0.1:11434/v1": {"current", "local/demo"},
	} {
		v := modelChoices("current", url, nil, book)
		got := make([]string, 0, len(v.All))
		for _, m := range v.All {
			got = append(got, m.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", url, got, want)
		}
	}
}

func TestMuseIdentity(t *testing.T) {
	const label, id = "Muse Ember 1.1", "meta/muse-ember-1.1"
	d, _, _, used := newTestChatDesk(t)
	if err := d.SetSettings(desktopconfig.Chat{URL: pricesURL, Model: label, SecondModel: label, PhoneModels: []string{label}}, "demo"); err != nil {
		t.Fatal(err)
	}
	gw := map[string]domain.ModelPrice{id: price(t, "0.07", "0.35")}
	loads := 0
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		loads++
		return domain.ModelCatalog{Prices: gw}, nil
	}
	rec := &callsRec{calls: []domain.ModelCall{
		call(t, d.now(), label).WithRoute(domain.GatewayRoute),
		call(t, d.now(), id).WithRoute(domain.GatewayRoute),
	}}
	d.calls = rec
	v, err := d.Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Recent) != 1 || len(v.All) != 1 || v.Recent[0] != v.All[0] || v.All[0].ID != id || v.All[0].Name != label || v.All[0].In != "0.07" || v.All[0].Out != "0.35" {
		t.Fatalf("picker: %+v", v)
	}
	if v.Current != label || v.Second != label || !slices.Equal(v.Phone, []string{label}) || phoneModelAllowed(d.config(), id) {
		t.Fatalf("implicit migration: %+v", v)
	}
	money, err := d.StatsMoney()
	if err != nil || money.Unpriced != 0 || !near(money.Spent, 2*(10*0.07+5*0.35)/1e6) || len(money.Models) != 1 || money.Models[0].ID != id || money.Models[0].Calls != 2 || !slices.Contains(money.Models[0].LogIDs, label) || !slices.Contains(money.Models[0].LogIDs, id) {
		t.Fatalf("money: %+v %v", money, err)
	}
	if err := d.SetModel(v.Recent[0].ID); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(d.settings.path)
	if err != nil || cfg.Chat.Model != id || cfg.Chat.SecondModel != label || !slices.Equal(cfg.Chat.PhoneModels, []string{label}) {
		t.Fatalf("saved model: %q %v", cfg.Chat.Model, err)
	}
	d.settings.cfg = cfg
	reopened := newChatDesk(d.settings, d.dir)
	reopened.model, reopened.calls, reopened.prices, reopened.now = d.model, d.calls, d.prices, d.now
	d = reopened
	if _, err := d.Ask(askReq{Question: "demo"}); err != nil {
		t.Fatal(err)
	}
	if used.Model != id || rec.calls[len(rec.calls)-1].Model() != id || rec.calls[0].Model() != label || rec.calls[len(rec.calls)-1].Route() != domain.GatewayRoute || loads != 2 {
		t.Fatalf("request=%q calls=%v loads=%d", used.Model, rec.calls, loads)
	}
	if err := d.SetModel("private/demo"); err != nil {
		t.Fatal(err)
	}
	if phoneModelAllowed(d.config(), id) || !phoneModelAllowed(d.config(), label) {
		t.Fatal("explicit phone list widened or lost")
	}
	if err := d.SetModel(id); err != nil {
		t.Fatal(err)
	}
	if err := d.SetModelPrice(label, "3", "4"); err != nil {
		t.Fatal(err)
	}
	money, err = d.StatsMoney()
	if err != nil || money.Models[0].PriceKey != priceKey(id, domain.GatewayRoute) || money.PriceNote == "" || !near(money.Spent, 2*(10*0.07+5*0.35)/1e6) {
		t.Fatalf("legacy custom rate: %+v, %v", money, err)
	}
	if err := d.SetModelPrice(priceKey(id, domain.GatewayRoute), "1", "2"); err != nil {
		t.Fatal(err)
	}
	v, err = d.Models()
	if err != nil {
		t.Fatal(err)
	}
	if !v.Recent[0].Own || v.Recent[0].In != "1" {
		t.Fatal(v.Recent)
	}
	money, err = d.StatsMoney()
	if err != nil {
		t.Fatal(err)
	}
	if !near(money.Spent, 40e-6) || money.Models[0].Source != "своя" {
		t.Fatal(money)
	}
}

func TestMuseUnresolved(t *testing.T) {
	const label, id = "Muse Ember 1.1", "meta/muse-ember-1.1"
	p := price(t, "0.07", "0.35")
	gw := map[string]domain.ModelPrice{id: p}
	for _, name := range []string{"Muse Ember", "Muse Ember 1.10", "other/muse-ember-1.1", "Muse Ember 1.1 extra", "museember1.1"} {
		v := modelChoices(name, pricesURL, nil, newModelBook(domain.ModelCatalog{Prices: gw}, nil))
		if v.Recent[0].ID != name || v.Recent[0].In != "" {
			t.Fatal(v)
		}
	}
	gw["other/muse-ember-1.1"] = p
	v := modelChoices(label, pricesURL, nil, newModelBook(domain.ModelCatalog{Prices: gw}, nil))
	if v.Recent[0].ID != label || v.Recent[0].In != "" || v.PriceNote == "" {
		t.Fatal(v)
	}
	d, _, _, _ := newTestChatDesk(t)
	d.calls = &callsRec{calls: []domain.ModelCall{call(t, d.now(), label), call(t, d.now(), id)}}
	if err := d.SetSettings(desktopconfig.Chat{URL: "http://127.0.0.1:11434/v1", Model: label}, ""); err != nil {
		t.Fatal(err)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		t.Fatal("local catalog lookup")
		return domain.ModelCatalog{}, nil
	}
	money, err := d.StatsMoney()
	if err != nil || money.Unpriced != 2 {
		t.Fatal(money, err)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{}, errors.New("offline")
	}
	if err := d.SetSettings(desktopconfig.Chat{URL: pricesURL, Model: label}, ""); err != nil {
		t.Fatal(err)
	}
	v, err = d.Models()
	if err != nil || v.Recent[0].ID != label || v.Recent[0].In != "" || !strings.Contains(v.PriceNote, "offline") || !strings.Contains(v.PriceNote, "ID") {
		t.Fatal(v, err)
	}
}

func TestMuseScopedRateSurvivesCatalogRecovery(t *testing.T) {
	const label, id = "Muse Ember 1.1", "meta/muse-ember-1.1"
	d, _, _, _ := newTestChatDesk(t)
	d.settings.cfg.Chat.Model = label
	d.calls = &callsRec{calls: []domain.ModelCall{call(t, d.now(), label).WithRoute(domain.GatewayRoute)}}
	var catalog domain.ModelCatalog
	d.prices = func(context.Context) (domain.ModelCatalog, error) { return catalog, nil }
	money, err := d.StatsMoney()
	if err != nil || len(money.Models) != 1 || money.Models[0].ID != label {
		t.Fatalf("without catalog: %+v, %v", money, err)
	}
	key := money.Models[0].PriceKey
	if err := d.SetModelPrice(key, "3", "4"); err != nil {
		t.Fatal(err)
	}
	catalog.Names = map[string]string{id: label}
	catalog.Prices = map[string]domain.ModelPrice{id: price(t, "0.07", "0.35")}
	v, err := d.Models()
	if err != nil || len(v.Recent) != 1 || len(v.All) != 1 || v.All[0] != v.Recent[0] || v.All[0].ID != id || !v.All[0].Own || v.All[0].In != "3" {
		t.Fatalf("recovered picker: %+v, %v", v, err)
	}
	money, err = d.StatsMoney()
	if err != nil || len(money.Models) != 1 || money.Models[0].ID != id || money.Models[0].PriceKey != priceKey(id, domain.GatewayRoute) || !near(money.Spent, 50e-6) {
		t.Fatalf("recovered pricing: %+v, %v", money, err)
	}
	const duplicate = "other/muse-ember-1.1"
	catalog.Names[duplicate] = label
	catalog.Prices[duplicate] = price(t, "1", "2")
	v, err = d.Models()
	if err != nil || len(v.All) != 3 || slices.ContainsFunc(v.All, func(m modelChoice) bool { return m.Catalog && m.Own }) {
		t.Fatalf("catalog collision inherited alias rate: %+v, %v", v, err)
	}
	delete(catalog.Names, duplicate)
	delete(catalog.Prices, duplicate)
	if err := d.SetModelPrice(money.Models[0].PriceKey, "5", "6"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetModelPrice(money.Models[0].PriceKey, "", ""); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(d.settings.path)
	if err != nil {
		t.Fatal(err)
	}
	d.settings.cfg = cfg
	v, err = d.Models()
	if err != nil || len(v.All) != 1 || v.All[0].Own || v.All[0].In != "0.07" {
		t.Fatalf("cleared price: %+v, %v", v, err)
	}
	catalog = domain.ModelCatalog{}
	money, err = d.StatsMoney()
	if err != nil || len(money.Models) != 1 || money.Models[0].ID != label || money.Models[0].Priced || money.Unpriced != 1 {
		t.Fatalf("fallback to cleared price while offline: %+v, %v", money, err)
	}
}

func TestMuseAfterLocalRequest(t *testing.T) {
	const id = "meta/muse-ember-1.1"
	d, m, _, _ := newTestChatDesk(t)
	m.usage = chat.Usage{In: 10, Out: 5, Counted: true}
	if err := d.SetSettings(desktopconfig.Chat{Model: id, URL: "http://127.0.0.1:11434/v1"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ask(askReq{Question: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSettings(desktopconfig.Chat{Model: "different", URL: pricesURL}, "demo"); err != nil {
		t.Fatal(err)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Prices: map[string]domain.ModelPrice{id: price(t, "1", "2")}}, nil
	}
	v, err := d.StatsMoney()
	if err != nil || v.Unpriced != 1 || v.Spent != 0 || v.Models[0].In != "" {
		t.Fatalf("local call after route change: %+v, %v", v, err)
	}
	models, err := d.Models()
	if err != nil || len(models.Recent) != 1 {
		t.Fatal(models, err)
	}
}

func TestMuseCatalogNameAndUnpricedCollision(t *testing.T) {
	const label, id = "Muse Ember 1.1", "meta/internal-demo"
	gw := domain.ModelCatalog{Names: map[string]string{id: label}, Prices: map[string]domain.ModelPrice{id: price(t, "0.07", "0.35")}}
	v := modelChoices(label, pricesURL, nil, newModelBook(gw, nil))
	if v.Recent[0].ID != id || v.Recent[0].Name != label || v.Recent[0].In != "0.07" {
		t.Fatal(v.Recent)
	}
	gw.Names["other/free"] = label
	v = modelChoices(label, pricesURL, nil, newModelBook(gw, nil))
	if v.Recent[0].ID != label || v.Recent[0].In != "" || len(v.All) != 3 {
		t.Fatal(v)
	}
	if cost := newModelBook(gw, nil).Estimate(call(t, time.Now(), label).WithRoute(domain.GatewayRoute)); cost.Source != usage.CostUnknown {
		t.Fatal("ambiguous name received price")
	}
}

func TestMoneyHistoryDoesNotResolveUnattributedLabel(t *testing.T) {
	const label, id = "Muse Ember 1.1", "meta/muse-ember-1.1"
	book := newModelBook(domain.ModelCatalog{Prices: map[string]domain.ModelPrice{id: price(t, "0.07", "0.35")}}, nil)
	past := call(t, time.Now(), label)
	view := modelChoices("other/current", pricesURL, []domain.ModelCall{past}, book)
	if len(view.Recent) != 1 || len(view.All) != 2 || view.PriceNote == "" {
		t.Fatalf("legacy alias linked to current route: %+v", view)
	}
	if cost := book.Estimate(past); cost.Source != usage.CostUnknown {
		t.Fatal("unattributed call priced")
	}
	view = modelChoices("other/current", pricesURL, []domain.ModelCall{past.WithRoute(domain.GatewayRoute)}, book)
	if len(view.Recent) != 2 || view.Recent[1].ID != id || view.Recent[1].In != "0.07" {
		t.Fatal(view.Recent)
	}
}
