// Package telegram implements the outbound subset of the Telegram Bot API.
package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"encoding/json/v2"
)

var botToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

func ValidToken(token string) bool { return botToken.MatchString(token) }

type Client struct {
	HTTP *http.Client
}

func (c Client) SendMessage(ctx context.Context, token string, chatID int64, message string) error {
	if !ValidToken(token) {
		return errors.New("проверьте токен бота Telegram")
	}
	payload, err := json.Marshal(struct {
		ChatID int64  `json:"chat_id"`
		Text   string `json:"text"`
	}{ChatID: chatID, Text: message})
	if err != nil {
		return errors.New("сообщение для Telegram не удалось подготовить")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.telegram.org/bot"+token+"/sendMessage", bytes.NewReader(payload))
	if err != nil {
		return errors.New("запрос к Telegram не удалось подготовить")
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		// net/http errors may contain the URL with the token.
		return errors.New("Telegram не подтвердил доставку — проверьте сеть и чат")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Telegram вернул HTTP %d — проверьте доступ бота к чату", resp.StatusCode)
	}
	var result struct {
		OK bool `json:"ok"`
	}
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 64<<10), &result); err != nil {
		return errors.New("Telegram вернул нечитаемый ответ — проверьте чат")
	}
	if !result.OK {
		return errors.New("Telegram отклонил сообщение — проверьте доступ бота к чату")
	}
	return nil
}
