package desktopconfig

import (
	"time"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// TelegramConnection holds the shared destination and last test result.
type TelegramConnection struct {
	ChatID     int64  `json:"chatId,omitzero"`
	Revision   uint64 `json:"revision,omitzero"`
	TestStatus string `json:"testStatus,omitempty"`
	TestError  string `json:"testError,omitempty"`
}

// TelegramDestination reads the legacy destination until the first shared save.
func (c Config) TelegramDestination() TelegramConnection {
	if c.Telegram != nil {
		if c.Telegram.ChatID != c.OzonTelegram.ChatID {
			// A downgraded DVK may have changed the mirrored legacy destination.
			return TelegramConnection{ChatID: c.OzonTelegram.ChatID, Revision: c.Telegram.Revision + 1}
		}
		return *c.Telegram
	}
	return TelegramConnection{ChatID: c.OzonTelegram.ChatID}
}

// OzonTelegram holds one desktop subscription. Its token belongs to the OS keychain.
type OzonTelegram struct {
	Enabled               bool                           `json:"enabled,omitzero"`
	ShopID                string                         `json:"shopId,omitempty"`
	AdsID                 string                         `json:"adsId,omitempty"`
	ChatID                int64                          `json:"chatId,omitzero"`
	DailyTime             string                         `json:"dailyTime,omitempty"`
	TimeZone              string                         `json:"timeZone,omitempty"`
	Seen                  map[string]time.Time           `json:"seen,omitempty"`
	UnconfirmedUntil      time.Time                      `json:"unconfirmedUntil,omitzero"`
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
