package markets

import (
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestEvaluateAttention(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	snapshot := AttentionWindow{
		From: "2026-01-01", To: "2026-01-09", LoadedAt: now.Add(-time.Hour),
	}
	policy := AttentionPolicy{MaxAge: 48 * time.Hour}
	ads := &AttentionAds{Window: snapshot, Campaign: "campaign", Rows: []AttentionAd{
		{SKU: "no-orders", Spend: domain.NewMoney(20000), Orders: new(uint64(0))},
		{SKU: "unknown", Spend: domain.NewMoney(20000)},
		{SKU: "converted", Spend: domain.NewMoney(20000), Orders: new(uint64(1))},
		{SKU: "no-spend", Orders: new(uint64(0))},
	}}
	shop := &AttentionShop{Window: snapshot, Days: 9, Rows: []AttentionStock{
		{SKU: "out", Ordered: 20, Cancelled: 2, Available: new(float64(0))},
		{SKU: "unknown", Ordered: 20},
		{SKU: "low-volume", Ordered: 4, Available: new(float64(0))},
		{SKU: "enough", Ordered: 20, Available: new(float64(200))},
	}}
	got := EvaluateAttention(now, policy, ads, shop)
	if got.Ads != AttentionReady || got.Shop != AttentionReady || len(got.Items) != 2 {
		t.Fatalf("unexpected result: %+v", got)
	}
	ad, stock := got.Items[0], got.Items[1]
	if ad.Kind != AttentionNoOrders || ad.SKU != "no-orders" || ad.Campaign != "campaign" ||
		ad.Spend != "200.00" || ad.Window != snapshot {
		t.Errorf("unexpected ad: %+v", ad)
	}
	if stock.Kind != AttentionLowStock || stock.SKU != "out" || stock.Stock == nil ||
		*stock.Stock != 0 || stock.OrdersPerDay != 2 || stock.Window != snapshot {
		t.Errorf("unexpected stock: %+v", stock)
	}
	if got.AdsIncomplete != 1 || got.ShopIncomplete != 1 {
		t.Errorf("incomplete rows: ads=%d shop=%d", got.AdsIncomplete, got.ShopIncomplete)
	}
}

func TestEvaluateAttentionSourceStatus(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	policy := AttentionPolicy{MaxAge: 48 * time.Hour}
	window := AttentionWindow{From: "2026-01-01", To: "2026-01-09", LoadedAt: now.Add(-time.Hour)}
	tests := []struct {
		name              string
		ads               *AttentionAds
		shop              *AttentionShop
		wantAds, wantShop AttentionSourceStatus
	}{
		{name: "missing", wantAds: AttentionMissing, wantShop: AttentionMissing},
		{name: "stale load", ads: &AttentionAds{Window: AttentionWindow{LoadedAt: now.Add(-49 * time.Hour)}},
			wantAds: AttentionStale, wantShop: AttentionMissing},
		{name: "open report or gap", ads: &AttentionAds{Window: AttentionWindow{From: window.From, To: "2026-01-10", LoadedAt: window.LoadedAt}},
			shop:    &AttentionShop{Window: window, Days: 9, HasGaps: true},
			wantAds: AttentionIncomplete, wantShop: AttentionIncomplete},
		{name: "historical report", ads: &AttentionAds{Window: AttentionWindow{From: window.From, To: "2026-01-06", LoadedAt: window.LoadedAt}},
			wantAds: AttentionStale, wantShop: AttentionMissing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateAttention(now, policy, tc.ads, tc.shop)
			if got.Ads != tc.wantAds || got.Shop != tc.wantShop || len(got.Items) != 0 {
				t.Errorf("unexpected result: %+v", got)
			}
		})
	}
}
