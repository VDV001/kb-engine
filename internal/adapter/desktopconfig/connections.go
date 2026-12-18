package desktopconfig

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// Подключения (решение владельца 06.11, вариант А): куда и с каким доступом
// ходит окно. Здесь — без секретов: вид, подпись, чей вход, включено ли;
// токены лежат в Связке ключей по id подключения. Источники и чат ссылаются
// на подключение по id.

// ConnKind is what an access is to.
type ConnKind string

const (
	// ConnGoogle — Google Диск: вход OAuth, только чтение.
	ConnGoogle ConnKind = "google"
	// ConnSpeech — сервер распознавания речи, OpenAI-совместимый
	// /audio/transcriptions (whisper.cpp, faster-whisper, OpenAI).
	ConnSpeech ConnKind = "speech"
	// ConnOzon — кабинет Ozon Seller API: Account — Client-Id, ключ в Связке.
	ConnOzon ConnKind = "ozon"
	// ConnWildberries reads seller reports with a token in the keychain.
	ConnWildberries ConnKind = "wildberries"
	// ConnYandexMarket reads orders and stocks by campaign ID.
	ConnYandexMarket ConnKind = "yandex-market"
	// ConnOzonAds — Ozon Performance API: Account — Client ID, секрет в Связке.
	ConnOzonAds ConnKind = "ozon-ads"
	// ConnMPStats — ключ API MPStats: аналитика ниш, ключ в Связке.
	ConnMPStats ConnKind = "mpstats"
)

// ErrConnections — список подключений не подходит.
var ErrConnections = errors.New("подключения не подходят")

// Connection is one access the window holds.
type Connection struct {
	ID      string   `json:"id"`
	Kind    ConnKind `json:"kind"`
	Name    string   `json:"name,omitempty"`
	Account string   `json:"account,omitempty"` // чей вход: e-mail
	URL     string   `json:"url,omitempty"`     // адрес сервера (распознавание речи)
	Model   string   `json:"model,omitempty"`   // имя модели на сервере
	Enabled bool     `json:"enabled"`
	// Share — человек разрешил давать данные подключения модели чата (кабинет
	// Ozon: инструменты магазина, #580); по умолчанию нет.
	Share bool `json:"share,omitempty"`
	// AgentPolicyVersion marks a decision to apply Share to the previously
	// available Drive search in the window's chat as well as to MCP.
	AgentPolicyVersion int `json:"agentPolicyVersion,omitempty"`
}

// CheckConnections validates the list: id есть и без повторов, подпись не
// длиннее 80 знаков. Неизвестный вид — не ошибка: его записала новая сборка.
func CheckConnections(list []Connection) error {
	seen := map[string]bool{}
	for _, c := range list {
		switch {
		case c.ID == "":
			return fmt.Errorf("%w: подключение без id", ErrConnections)
		case seen[c.ID]:
			return fmt.Errorf("%w: id %q дважды", ErrConnections, c.ID)
		case utf8.RuneCountInString(c.Name) > 80:
			return fmt.Errorf("%w: подпись длиннее 80 знаков", ErrConnections)
		}
		if c.Kind == ConnSpeech {
			if err := CheckServerURL(c.URL); err != nil {
				return fmt.Errorf("%w: %s: %w", ErrConnections, c.ID, err)
			}
		}
		seen[c.ID] = true
	}
	return nil
}

// Connection returns the connection id.
func (c Config) Connection(id string) (Connection, bool) {
	for _, x := range c.Connections {
		if x.ID == id {
			return x, true
		}
	}
	return Connection{}, false
}
