package markets

import (
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

type AttentionSourceStatus string

const (
	AttentionMissing    AttentionSourceStatus = "missing"
	AttentionStale      AttentionSourceStatus = "stale"
	AttentionIncomplete AttentionSourceStatus = "incomplete"
	AttentionReady      AttentionSourceStatus = "ready"
)

type AttentionKind string

const (
	AttentionNoOrders AttentionKind = "cpc_no_orders"
	AttentionLowStock AttentionKind = "low_stock"
)

type AttentionPolicy struct {
	MaxAge time.Duration
}

type AttentionWindow struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	LoadedAt time.Time `json:"loadedAt"`
}

type AttentionAds struct {
	Window   AttentionWindow
	Campaign string
	Rows     []AttentionAd
}

type AttentionAd struct {
	SKU    string
	Spend  domain.Money
	Orders *uint64
}

type AttentionShop struct {
	Window  AttentionWindow
	Days    int
	HasGaps bool
	Rows    []AttentionStock
}

type AttentionStock struct {
	SKU       string
	Ordered   float64
	Cancelled float64
	Available *float64
}

type AttentionItem struct {
	Kind         AttentionKind   `json:"kind"`
	SKU          string          `json:"sku"`
	Window       AttentionWindow `json:"window"`
	Campaign     string          `json:"campaign,omitempty"`
	Spend        string          `json:"spend,omitempty"`
	Stock        *float64        `json:"stock,omitzero"`
	OrdersPerDay float64         `json:"ordersPerDay,omitzero"`
}

type AttentionResult struct {
	Ads            AttentionSourceStatus `json:"ads"`
	Shop           AttentionSourceStatus `json:"shop"`
	AdsIncomplete  int                   `json:"adsIncomplete"`
	ShopIncomplete int                   `json:"shopIncomplete"`
	Items          []AttentionItem       `json:"items"`
}

// EvaluateAttention uses the caller's clock and the latest saved snapshots.
// The stock rule shares the two-week horizon and minimum sample with the shop.
func EvaluateAttention(now time.Time, policy AttentionPolicy, ads *AttentionAds, shop *AttentionShop) AttentionResult {
	result := AttentionResult{Ads: AttentionMissing, Shop: AttentionMissing, Items: []AttentionItem{}}
	if ads != nil {
		result.Ads = attentionSourceStatus(now, policy, ads.Window)
		if result.Ads == AttentionReady {
			for _, row := range ads.Rows {
				if row.Orders == nil {
					result.AdsIncomplete++
					continue
				}
				if row.Spend.Kopecks() > 0 && *row.Orders == 0 {
					result.Items = append(result.Items, AttentionItem{Kind: AttentionNoOrders, SKU: row.SKU,
						Window: ads.Window, Campaign: ads.Campaign, Spend: row.Spend.String()})
				}
			}
		}
	}
	if shop != nil {
		result.Shop = attentionSourceStatus(now, policy, shop.Window)
		if result.Shop == AttentionReady && (shop.Days <= 0 || shop.HasGaps) {
			result.Shop = AttentionIncomplete
		}
		if result.Shop == AttentionReady {
			for _, row := range shop.Rows {
				if row.Available == nil {
					result.ShopIncomplete++
					continue
				}
				sold := row.Ordered - row.Cancelled
				if urgent, _ := domain.Supply(sold, *row.Available, shop.Days); urgent {
					result.Items = append(result.Items, AttentionItem{Kind: AttentionLowStock, SKU: row.SKU,
						Window: shop.Window, Stock: new(*row.Available), OrdersPerDay: sold / float64(shop.Days)})
				}
			}
		}
	}
	return result
}

func attentionSourceStatus(now time.Time, policy AttentionPolicy, window AttentionWindow) AttentionSourceStatus {
	if !window.LoadedAt.IsZero() && now.Sub(window.LoadedAt) > policy.MaxAge {
		return AttentionStale
	}
	from, fromErr := time.ParseInLocation(time.DateOnly, window.From, now.Location())
	to, toErr := time.ParseInLocation(time.DateOnly, window.To, now.Location())
	if policy.MaxAge <= 0 || window.LoadedAt.IsZero() || window.LoadedAt.After(now) ||
		fromErr != nil || toErr != nil || from.After(to) || to.AddDate(0, 0, 1).After(window.LoadedAt) ||
		window.To >= now.Format(time.DateOnly) {
		return AttentionIncomplete
	}
	if now.Sub(to.AddDate(0, 0, 1)) > policy.MaxAge {
		return AttentionStale
	}
	return AttentionReady
}
