package main

import (
	"encoding/json/v2"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestAttentionShopViewExposesFullSnapshotTime(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	minute := from.AddDate(0, 0, 10)
	settings := &folderSettings{path: filepath.Join(t.TempDir(), "config.json")}
	for _, snapshotAt := range []time.Time{minute.Add(time.Second), minute.Add(45 * time.Second)} {
		load := shopLoad{From: from, To: from.AddDate(0, 0, 9), At: snapshotAt}
		view, err := settings.shopFor("test-store", load, lastDays(load), load.To)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			SnapshotAt time.Time `json:"snapshotAt"`
		}
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		if !wire.SnapshotAt.Equal(snapshotAt) || view.LoadedAt != minute.Format("02.01.2006 15:04") {
			t.Fatalf("snapshot instant %v, display time %q, want %v", wire.SnapshotAt, view.LoadedAt, snapshotAt)
		}
	}
}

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
