package main

import (
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestAttentionUsesKnownStockAndLatestCPC(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	load := shopLoad{From: now.AddDate(0, 0, -9), To: now.AddDate(0, 0, -1), At: now,
		Posts: []markets.OzonPosting{{At: now.AddDate(0, 0, -2), Items: []markets.OzonItem{
			{SKU: "stock-known", Name: "Known stock", Qty: 20}, {SKU: "stock-missing", Name: "Missing stock", Qty: 20},
		}}},
		Stock: []markets.OzonStock{{SKU: "stock-known", Qty: 0}},
	}
	shop, err := attentionShop(load)
	if err != nil {
		t.Fatal(err)
	}
	ads := attentionAds(&adsReportView{
		Model: "CPC", Campaign: "campaign", From: "2026-01-01", To: "2026-01-09", LoadedAt: now,
		Rows: []adsProduct{
			{SKU: "ad", Spend: "100.00", Orders: new(uint64(0))},
			{SKU: "malformed", Spend: "invalid", Orders: new(uint64(0))},
		},
	})
	got := markets.EvaluateAttention(now, markets.AttentionPolicy{MaxAge: 48 * time.Hour}, ads, shop)
	if len(got.Items) != 2 || got.Items[0].SKU != "ad" || got.Items[1].SKU != "stock-known" ||
		got.AdsIncomplete != 1 || got.ShopIncomplete != 1 {
		t.Fatalf("unexpected result: %+v", got)
	}
}
