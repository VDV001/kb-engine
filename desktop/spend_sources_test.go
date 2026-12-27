package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/usagejsonl"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

func TestSpendSourcesFromJournal(t *testing.T) {
	const id, fallback, chatID = "provider/demo", "other/fallback", "aaaaaaaaaaaaaaaa"
	d, _, _, _ := newTestChatDesk(t)
	if err := d.SetSettings(desktopconfig.Chat{URL: pricesURL, Model: id}, "synthetic"); err != nil {
		t.Fatal(err)
	}
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{Prices: map[string]domain.ModelPrice{
			id: price(t, "1", "2"), fallback: price(t, "2", "10"),
		}}, nil
	}
	key := priceKey(id, domain.GatewayRoute)
	if err := d.SetModelPrice(key, "3", "4"); err != nil {
		t.Fatal(err)
	}
	journal := usagejsonl.Journal{Path: filepath.Join(t.TempDir(), "usage.jsonl")}
	d.calls = journal
	now := d.now()
	mk := func(i int, model string, route domain.ModelRoute, counted, failed bool) domain.ModelCall {
		c, err := domain.NewModelCall(now.Add(-time.Duration(i)*time.Minute), domain.CallAnswer, model, 10, 5, counted, time.Second, time.Second, failed)
		if err != nil {
			t.Fatal(err)
		}
		return c.WithRoute(route).WithChat(chatID)
	}
	billed := func(c domain.ModelCall, amount int64) domain.ModelCall {
		c, err := c.WithCost(amount)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	calls := []domain.ModelCall{
		billed(mk(1, id, domain.GatewayRoute, true, true), 214_970_000),
		billed(mk(2, id, domain.GatewayRoute, true, false), 0),
		mk(3, id, domain.GatewayRoute, true, false),
		mk(4, id, domain.GatewayRoute, true, false).WithDetails(domain.CallDetails{ResponseModel: fallback}),
		mk(5, id, "", true, false),
		mk(6, id, domain.GatewayRoute, false, true),
		mk(7, fallback, domain.GatewayRoute, true, false).WithDetails(domain.CallDetails{CacheRead: new(3)}),
	}
	for _, c := range calls {
		if err := journal.Record(c); err != nil {
			t.Fatal(err)
		}
	}
	check := func(estimate, own string) {
		t.Helper()
		r, err := d.Stats(1)
		if err != nil {
			t.Fatal(err)
		}
		m, err := d.StatsMoney()
		if err != nil {
			t.Fatal(err)
		}
		want := spendBreakdownView{ActualPico: "214970000", EstimatedPico: estimate, ActualCalls: 2, EstimatedCalls: 2, UnknownCalls: 3}
		if r.Total.Spend != want || r.Days[0].Spend != want || m.Spend != want || m.DaySpend[len(m.DaySpend)-1] != want ||
			m.Chats[0].Spend != want || m.Purposes[0].Spend != want || r.Purposes[0].Spend != want {
			t.Fatalf("period/day/chat/purpose: report=%+v money=%+v", r, m)
		}
		if len(m.Models) != 3 || m.Models[0].Spend != (spendBreakdownView{
			ActualPico: "214970000", EstimatedPico: own, ActualCalls: 2, EstimatedCalls: 1, UnknownCalls: 1,
		}) {
			t.Fatalf("models: %+v", m.Models)
		}
		if m.Models[1].ID != fallback || m.Models[1].PriceKey != priceKey(fallback, domain.GatewayRoute) ||
			m.Models[1].Spend.EstimatedPico != "70000000" || m.Models[1].Spend.UnknownCalls != 1 {
			t.Fatalf("fallback tariff row: %+v", m.Models[1])
		}
		wantPrices := []statsCallPrice{
			{Source: usage.CostActual, Pico: "214970000"},
			{Source: usage.CostActual, Pico: "0"},
			{Source: usage.CostOwn, Pico: own},
			{Source: usage.CostCatalog, Pico: "70000000"},
			{Source: usage.CostUnknown}, {Source: usage.CostUnknown}, {Source: usage.CostUnknown},
		}
		if len(r.Calls) != len(wantPrices) || !r.Calls[0].Failed {
			t.Fatalf("journal: %+v", r.Calls)
		}
		if row := r.Calls[3]; row.Model != id || row.ReportingModel != fallback || row.ResponseModel != fallback {
			t.Fatalf("fallback journal identity: %+v", row)
		}
		for i, want := range wantPrices {
			if r.Calls[i].Price != want {
				t.Errorf("row %d: got %+v, want %+v", i, r.Calls[i].Price, want)
			}
		}
	}
	check("120000000", "50000000")
	if err := d.SetModelPrice(key, "8", "6"); err != nil {
		t.Fatal(err)
	}
	check("180000000", "110000000")
}

func TestSpendLimitForecastAndSharesAboveInt64(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	d.prices = nil
	if err := d.SetSpendLimit("9500000"); err != nil {
		t.Fatal(err)
	}
	c, err := domain.NewBilledModelCall(d.now(), domain.CallAnswer, "demo", 5_000_000_000_000_000_000, time.Second, false)
	if err != nil {
		t.Fatal(err)
	}
	d.calls = &callsRec{calls: []domain.ModelCall{c.WithChat("aaaaaaaaaaaaaaaa"), c.WithChat("bbbbbbbbbbbbbbbb")}}
	v, err := d.StatsMoney()
	if err != nil || v.Spend.ActualPico != "10000000000000000000" || v.Spent != 10_000_000 ||
		v.Purposes[0].Cost != 10_000_000 || v.Models[0].Cost != 10_000_000 || v.Days[len(v.Days)-1] != 10_000_000 ||
		v.Forecast != 10_000_000*float64(v.DaysInMonth)/float64(v.DaysPassed) || v.Chats[0].Share != .5 || v.Chats[1].Share != .5 {
		t.Fatalf("large expense: %+v, %v", v, err)
	}
}

func TestSpendTierOnlyTariffIsVisible(t *testing.T) {
	const id = "provider/tiered"
	d, _, _, _ := newTestChatDesk(t)
	d.prices = func(context.Context) (domain.ModelCatalog, error) {
		return domain.ModelCatalog{
			Names: map[string]string{id: "Tiered"},
			Tariffs: map[string]domain.ModelTariff{id: {
				Input:  []domain.TokenTier{{Max: 100_001, Pico: 10}, {Min: 100_001, Pico: 20}},
				Output: []domain.TokenTier{{Pico: 3}},
			}},
		}, nil
	}
	d.calls = &callsRec{calls: []domain.ModelCall{call(t, d.now(), id).WithRoute(domain.GatewayRoute)}}
	v, err := d.StatsMoney()
	if err != nil || len(v.Models) != 1 || v.Models[0].CatalogPricing != "tiered" || v.Models[0].Source != "шлюз" ||
		v.Models[0].Spend.EstimatedPico != "115" || v.Models[0].In != "" {
		t.Fatalf("tier-only tariff: %+v, %v", v, err)
	}
}
