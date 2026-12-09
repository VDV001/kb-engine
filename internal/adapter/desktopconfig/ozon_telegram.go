package desktopconfig

import "time"

// OzonTelegram holds one desktop subscription. Its token belongs to the OS keychain.
type OzonTelegram struct {
	Enabled               bool                 `json:"enabled,omitzero"`
	ShopID                string               `json:"shopId,omitempty"`
	AdsID                 string               `json:"adsId,omitempty"`
	ChatID                int64                `json:"chatId,omitzero"`
	DailyTime             string               `json:"dailyTime,omitempty"`
	TimeZone              string               `json:"timeZone,omitempty"`
	Seen                  map[string]time.Time `json:"seen,omitempty"`
	LastSent              time.Time            `json:"lastSent,omitzero"`
	LastError             string               `json:"lastError,omitempty"`
	AwaitingDeliveryCheck bool                 `json:"awaitingDeliveryCheck,omitzero"`
}
