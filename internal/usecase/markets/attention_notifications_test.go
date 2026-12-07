package markets

import "testing"

func TestAttentionNotificationOnlyCountsNewReadyAlerts(t *testing.T) {
	window := AttentionWindow{From: "2026-01-01", To: "2026-01-07"}
	ad := AttentionItem{Kind: AttentionNoOrders, SKU: "test-ad", Campaign: "campaign-a", Window: window}
	stock := AttentionItem{Kind: AttentionLowStock, SKU: "test-stock", Window: window}
	report := AttentionResult{Ads: AttentionReady, Shop: AttentionStale, Items: []AttentionItem{ad, stock, ad}}

	var batch AttentionNotification
	batch = PlanAttentionNotification(report, "shop", "ads", nil)
	if batch.Ads != 1 || batch.Shop != 0 || len(batch.Keys) != 1 {
		t.Fatalf("batch = %+v", batch)
	}
	seen := map[string]bool{batch.Keys[0]: true}
	ad.Spend = "101.00"
	report.Items = []AttentionItem{ad}
	if got := PlanAttentionNotification(report, "shop", "ads", seen); len(got.Keys) != 0 {
		t.Fatalf("reload of same alert = %+v", got)
	}
	ad.Window.To = "2026-01-08"
	report.Items = []AttentionItem{ad}
	if got := PlanAttentionNotification(report, "shop", "ads", seen); got.Ads != 1 {
		t.Fatalf("new period = %+v", got)
	}
	report.Items = []AttentionItem{stock}
	report.Shop = AttentionReady
	if got := PlanAttentionNotification(report, "", "ads", seen); got.Shop != 0 {
		t.Fatalf("unselected shop = %+v", got)
	}
	if got := PlanAttentionNotification(report, "shop", "ads", seen); got.Shop != 1 {
		t.Fatalf("ready stock = %+v", got)
	}
}
