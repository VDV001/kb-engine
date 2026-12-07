package markets

import (
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// AttentionSourceStatus describes whether a saved source can be evaluated.
type AttentionSourceStatus string

// States for the most recent snapshot of a selected source.
const (
	AttentionMissing    AttentionSourceStatus = "missing"
	AttentionStale      AttentionSourceStatus = "stale"
	AttentionIncomplete AttentionSourceStatus = "incomplete"
	AttentionReady      AttentionSourceStatus = "ready"
)

// AttentionKind identifies a rule that produced an item.
type AttentionKind string

// Rules supported by seller attention.
const (
	AttentionNoOrders AttentionKind = "cpc_no_orders"
	AttentionLowStock AttentionKind = "low_stock"
)

// AttentionPolicy defines when a saved observation is too old to evaluate.
type AttentionPolicy struct {
	MaxAge time.Duration
}

// AttentionWindow identifies the reported dates and the observation time.
type AttentionWindow struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	LoadedAt time.Time `json:"loadedAt"`
}

// AttentionAds holds the latest CPC snapshot for one campaign.
type AttentionAds struct {
	Window   AttentionWindow
	Campaign string
	Rows     []AttentionAd
}

// AttentionAd holds the CPC figures needed to evaluate one SKU.
type AttentionAd struct {
	SKU    string
	Spend  domain.Money
	Orders *uint64
}

// AttentionShop holds a seller snapshot with its coverage and observed stock.
type AttentionShop struct {
	Window  AttentionWindow
	Days    int
	HasGaps bool
	Rows    []AttentionStock
}

// AttentionStock holds observed stock and orders for one SKU.
type AttentionStock struct {
	SKU       string
	Ordered   float64
	Cancelled float64
	Available *float64
}

// AttentionItem describes one deviation and its source figures.
type AttentionItem struct {
	Kind         AttentionKind   `json:"kind"`
	SKU          string          `json:"sku"`
	Window       AttentionWindow `json:"window"`
	Campaign     string          `json:"campaign,omitempty"`
	Spend        string          `json:"spend,omitempty"`
	Stock        *float64        `json:"stock,omitzero"`
	OrdersPerDay float64         `json:"ordersPerDay,omitzero"`
}

// AttentionResult contains eligible signals and the state of each source.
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
	result.evaluateAds(now, policy, ads)
	result.evaluateShop(now, policy, shop)
	return result
}

func (r *AttentionResult) evaluateAds(now time.Time, policy AttentionPolicy, ads *AttentionAds) {
	if ads == nil {
		return
	}
	r.Ads = attentionSourceStatus(now, policy, ads.Window)
	if r.Ads != AttentionReady {
		return
	}
	for _, row := range ads.Rows {
		if row.Orders == nil {
			r.AdsIncomplete++
			continue
		}
		if row.Spend.Kopecks() > 0 && *row.Orders == 0 {
			r.Items = append(r.Items, AttentionItem{Kind: AttentionNoOrders, SKU: row.SKU,
				Window: ads.Window, Campaign: ads.Campaign, Spend: row.Spend.String()})
		}
	}
}

func (r *AttentionResult) evaluateShop(now time.Time, policy AttentionPolicy, shop *AttentionShop) {
	if shop == nil {
		return
	}
	r.Shop = attentionSourceStatus(now, policy, shop.Window)
	if r.Shop != AttentionReady {
		return
	}
	if shop.Days <= 0 || shop.HasGaps {
		r.Shop = AttentionIncomplete
		return
	}
	for _, row := range shop.Rows {
		if row.Available == nil {
			r.ShopIncomplete++
			continue
		}
		sold := row.Ordered - row.Cancelled
		if urgent, _ := domain.Supply(sold, *row.Available, shop.Days); urgent {
			r.Items = append(r.Items, AttentionItem{Kind: AttentionLowStock, SKU: row.SKU,
				Window: shop.Window, Stock: new(*row.Available), OrdersPerDay: sold / float64(shop.Days)})
		}
	}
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
