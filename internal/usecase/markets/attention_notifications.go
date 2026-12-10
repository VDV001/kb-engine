package markets

import (
	"crypto/sha256"
	"fmt"
)

// AttentionNotification groups unseen seller signals for one Telegram summary.
type AttentionNotification struct {
	Ads   int
	Shop  int
	Keys  []string
	Items []AttentionItem
}

// PlanAttentionNotification groups unseen alerts from ready, selected sources.
// Reloading the same period or changing its metrics leaves the alert identity intact.
func PlanAttentionNotification(result AttentionResult, shopID, adsID string, seen map[string]bool) AttentionNotification {
	var batch AttentionNotification
	taken := make(map[string]bool)
	for _, item := range result.Items {
		var source string
		var count *int
		switch item.Kind {
		case AttentionNoOrders:
			if result.Ads != AttentionReady {
				continue
			}
			source, count = adsID, &batch.Ads
		case AttentionLowStock:
			if result.Shop != AttentionReady {
				continue
			}
			source, count = shopID, &batch.Shop
		default:
			continue
		}
		if source == "" {
			continue
		}
		identity := fmt.Sprintf("%q %q %q %q %q %q", source, item.Kind, item.SKU,
			item.Campaign, item.Window.From, item.Window.To)
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
		if seen[key] || taken[key] {
			continue
		}
		taken[key] = true
		batch.Keys = append(batch.Keys, key)
		batch.Items = append(batch.Items, item)
		*count += 1
	}
	return batch
}
