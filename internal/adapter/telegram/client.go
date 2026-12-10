// Package telegram implements the outbound subset of the Telegram Bot API.
package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"encoding/json/v2"
)

var botToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

const (
	// ponytail: one in-process retry keeps a rate limit from blocking the
	// notification worker indefinitely. Longer waits require a durable outbox.
	maxRetryWait = 30 * time.Second
	noRetry      = -1 * time.Second
)

// ValidToken checks the syntax of a bot token.
func ValidToken(token string) bool { return botToken.MatchString(token) }

// Client sends messages through the Telegram Bot API.
type Client struct {
	HTTP *http.Client
}

// Rejection means Telegram explicitly refused the message.
type Rejection struct{ message string }

func (e Rejection) Error() string { return e.message }

// SendMessage sends a message and retries at most once after an explicit rate limit.
func (c Client) SendMessage(ctx context.Context, token string, chatID int64, message string) error {
	return c.sendMessage(ctx, token, outgoingMessage{ChatID: chatID, Text: message})
}

type outgoingMessage struct {
	ChatID      int64           `json:"chat_id"`
	Text        string          `json:"text"`
	ReplyMarkup *inlineKeyboard `json:"reply_markup,omitzero"`
}

type inlineKeyboard struct {
	Rows [][]inlineButton `json:"inline_keyboard"`
}

type inlineButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// SendMessageWithLink sends one link button in the same request as the message.
func (c Client) SendMessageWithLink(ctx context.Context, token string, chatID int64, message, label, link string) error {
	destination, err := url.Parse(link)
	if err != nil || destination.Scheme != "https" || destination.Hostname() == "" ||
		destination.User != nil || strings.TrimSpace(label) == "" {
		return errors.New("ссылка для кнопки Telegram должна использовать HTTPS без учётных данных")
	}
	return c.sendMessage(ctx, token, outgoingMessage{
		ChatID: chatID, Text: message,
		ReplyMarkup: &inlineKeyboard{Rows: [][]inlineButton{{{Text: label, URL: destination.String()}}}},
	})
}

func (c Client) sendMessage(ctx context.Context, token string, message outgoingMessage) error {
	if !ValidToken(token) {
		return errors.New("проверьте токен бота Telegram")
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return errors.New("сообщение для Telegram не удалось подготовить")
	}
	client := http.Client{Timeout: 10 * time.Second}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	endpoint := "https://api.telegram.org/bot" + token + "/sendMessage"
	delay, err := sendAttempt(ctx, &client, endpoint, payload)
	if delay < 0 || delay > maxRetryWait {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	var retryErr error
	select {
	case <-ctx.Done():
		retryErr = fmt.Errorf("повтор отправки в Telegram отменён: %w", ctx.Err())
	case <-timer.C:
		_, retryErr = sendAttempt(ctx, &client, endpoint, payload)
	}
	return deliveryOutcome(err, retryErr)
}

func deliveryOutcome(firstErr, retryErr error) error {
	_, firstRejected := errors.AsType[Rejection](firstErr)
	_, retryRejected := errors.AsType[Rejection](retryErr)
	if retryRejected && !firstRejected {
		return firstErr
	}
	// A context error is exposed only if the retry was canceled before dispatch.
	if firstRejected && (errors.Is(retryErr, context.Canceled) || errors.Is(retryErr, context.DeadlineExceeded)) {
		return errors.Join(firstErr, retryErr)
	}
	return retryErr
}

func sendAttempt(ctx context.Context, client *http.Client, endpoint string, payload []byte) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return noRetry, fmt.Errorf("отправка в Telegram отменена: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return noRetry, errors.New("запрос к Telegram не удалось подготовить")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		// net/http errors may contain the URL with the token.
		return noRetry, errors.New("доставка в Telegram не подтверждена — проверьте сеть и чат")
	}
	defer func() { _ = resp.Body.Close() }()
	return messageResponse(resp)
}

func messageResponse(resp *http.Response) (time.Duration, error) {
	if resp.StatusCode == http.StatusTooManyRequests {
		delay, rejected := retryDelay(resp, time.Now())
		const message = "частота отправки в Telegram ограничена (HTTP 429)"
		if rejected {
			return delay, Rejection{message: message}
		}
		return noRetry, errors.New(message)
	}
	var result struct {
		OK *bool `json:"ok"`
	}
	decodeErr := json.UnmarshalRead(io.LimitReader(resp.Body, 64<<10), &result)
	if resp.StatusCode != http.StatusOK {
		message := fmt.Sprintf("ответ Telegram HTTP %d — проверьте доступ бота к чату", resp.StatusCode)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && decodeErr == nil && result.OK != nil && !*result.OK {
			return noRetry, Rejection{message: message}
		}
		return noRetry, errors.New(message)
	}
	if decodeErr != nil || result.OK == nil {
		return noRetry, errors.New("нечитаемый ответ Telegram — проверьте чат")
	}
	if !*result.OK {
		return noRetry, Rejection{message: "сообщение отклонено Telegram — проверьте доступ бота к чату"}
	}
	return noRetry, nil
}

func retryDelay(resp *http.Response, now time.Time) (time.Duration, bool) {
	delay := noRetry
	header := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		delay = retrySeconds(seconds)
	} else if date, err := http.ParseTime(header); err == nil {
		delay = max(0, date.Sub(now))
	}
	var result struct {
		OK         *bool `json:"ok"`
		Parameters struct {
			RetryAfter *uint64 `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 64<<10), &result); err != nil {
		return delay, false
	}
	if result.OK != nil && *result.OK {
		return noRetry, false
	}
	if result.Parameters.RetryAfter != nil {
		delay = max(delay, retrySeconds(*result.Parameters.RetryAfter))
	}
	return delay, result.OK != nil
}

func retrySeconds(seconds uint64) time.Duration {
	if seconds > uint64(maxRetryWait/time.Second) {
		return maxRetryWait + time.Second
	}
	return time.Duration(seconds) * time.Second
}
