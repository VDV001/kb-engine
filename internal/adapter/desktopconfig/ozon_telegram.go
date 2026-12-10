package desktopconfig

import (
	"time"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// OzonTelegram holds one desktop subscription. Its token belongs to the OS keychain.
type OzonTelegram struct {
	Enabled               bool                           `json:"enabled,omitzero"`
	ShopID                string                         `json:"shopId,omitempty"`
	AdsID                 string                         `json:"adsId,omitempty"`
	ChatID                int64                          `json:"chatId,omitzero"`
	DailyTime             string                         `json:"dailyTime,omitempty"`
	TimeZone              string                         `json:"timeZone,omitempty"`
	Seen                  map[string]time.Time           `json:"seen,omitempty"`
	LastSent              time.Time                      `json:"lastSent,omitzero"`
	LastError             string                         `json:"lastError,omitempty"`
	AwaitingDeliveryCheck bool                           `json:"awaitingDeliveryCheck,omitzero"`
	Summaries             map[string]OzonTelegramSummary `json:"summaries,omitempty"`
	LinkServerID          string                         `json:"linkServerId,omitempty"`
}

// OzonTelegramSummary is the local source data for a summary reference.
type OzonTelegramSummary struct {
	ExpiresAt time.Time               `json:"expiresAt"`
	ShopID    string                  `json:"shopId,omitempty"`
	AdsID     string                  `json:"adsId,omitempty"`
	ServerID  string                  `json:"serverId,omitempty"`
	Items     []markets.AttentionItem `json:"items"`
}
