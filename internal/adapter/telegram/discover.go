package telegram

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"encoding/json/v2"
)

// ChatDestination identifies a chat in which a start command was received.
type ChatDestination struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Type  string `json:"type"`
}

const maxDiscoveryResponse = 4 << 20

var startCommand = regexp.MustCompile(`^/start(?:@[A-Za-z0-9_]+)?$`)

type discoveryChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// DiscoverChats reads the earliest pending updates without acknowledging them
// or changing the bot's update subscriptions.
func (c Client) DiscoverChats(ctx context.Context, token string) ([]ChatDestination, error) {
	if !ValidToken(token) {
		return nil, errors.New("проверьте токен бота Telegram")
	}
	client := http.Client{Timeout: 10 * time.Second}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// ponytail: inspect only the first 100 pending updates. Finding later or
	// already acknowledged commands requires a separate update consumer.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+token+"/getUpdates",
		strings.NewReader(`{"limit":100,"timeout":0}`))
	if err != nil {
		return nil, errors.New("запрос к Telegram не удалось подготовить")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("не удалось получить чаты Telegram — проверьте сеть и токен бота")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ответ Telegram HTTP %d — не удалось получить чаты", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryResponse+1))
	if err != nil || len(body) > maxDiscoveryResponse {
		return nil, errors.New("не удалось прочитать ответ Telegram или превышен лимит размера")
	}
	return decodeDiscoveredChats(body)
}

func decodeDiscoveredChats(body []byte) ([]ChatDestination, error) {
	var result struct {
		OK      bool `json:"ok"`
		Updates []struct {
			Message struct {
				Chat discoveryChat `json:"chat"`
				Text string        `json:"text"`
			} `json:"message"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &result); err != nil || !result.OK || result.Updates == nil {
		return nil, errors.New("не удалось получить список обновлений Telegram — проверьте настройки бота")
	}
	chats := make([]ChatDestination, 0)
	seen := make(map[int64]bool)
	for _, update := range result.Updates {
		chat := update.Message.Chat
		if chat.ID == 0 || seen[chat.ID] {
			continue
		}
		switch chat.Type {
		case "private", "group", "supergroup":
		default:
			continue
		}
		// Commands may carry a deep-link argument after whitespace.
		fields := strings.Fields(update.Message.Text)
		if len(fields) == 0 || !strings.HasPrefix(update.Message.Text, "/start") || !startCommand.MatchString(fields[0]) {
			continue
		}
		id := strconv.FormatInt(chat.ID, 10)
		username := ""
		if chat.Username != "" {
			username = "@" + chat.Username
		}
		title := cmp.Or(strings.TrimSpace(chat.Title), strings.TrimSpace(chat.FirstName+" "+chat.LastName), username, id)
		chats = append(chats, ChatDestination{ID: id, Title: title, Type: chat.Type})
		seen[chat.ID] = true
	}
	return chats, nil
}
