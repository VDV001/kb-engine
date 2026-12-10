package telegram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"encoding/json/v2"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestSendMessage(t *testing.T) {
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != "https://api.telegram.org/bot123:fixture/sendMessage" ||
			req.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
		}
		var body struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
		}
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		if body.ChatID != -100123 || body.Text != "Проверка" {
			t.Fatalf("unexpected body: %+v", body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}}
	if err := client.SendMessage(t.Context(), "123:fixture", -100123, "Проверка"); err != nil {
		t.Fatal(err)
	}
}

func TestSendMessageWithLinkSendsOnlyAHTTPSButton(t *testing.T) {
	const link = "https://kb.fixture.test/m/ozon-summary.html#0123456789abcdef0123456789abcdef"
	calls := 0
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		var body struct {
			ChatID      int64  `json:"chat_id"`
			Text        string `json:"text"`
			ReplyMarkup struct {
				Keyboard [][]struct {
					Text string `json:"text"`
					URL  string `json:"url"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		if body.ChatID != 42 || body.Text != "Сводка" || len(body.ReplyMarkup.Keyboard) != 1 ||
			len(body.ReplyMarkup.Keyboard[0]) != 1 || body.ReplyMarkup.Keyboard[0][0].Text != "Открыть" ||
			body.ReplyMarkup.Keyboard[0][0].URL != link {
			t.Fatalf("unexpected summary message: %+v", body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}}
	if err := client.SendMessageWithLink(t.Context(), "123:fixture", 42, "Сводка", "Открыть", link); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		"dvk-ozon://attention/v1/0123456789abcdef0123456789abcdef",
		"https://fixture:secret@kb.fixture.test/m/ozon-summary.html",
		"http://kb.fixture.test/m/ozon-summary.html",
	} {
		if err := client.SendMessageWithLink(t.Context(), "123:fixture", 42, "Сводка", "Открыть", invalid); err == nil ||
			strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe link error = %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("unexpected request count: %d", calls)
	}
}

func TestSendMessageRedactsTransportAndTelegramErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		rejected   bool
	}{
		{"network", "", 0, false},
		{"bot rejected", `{"ok":false,"description":"123:fixture"}`, 200, true},
		{"bot forbidden", `{"ok":false,"description":"123:fixture"}`, 403, true},
		{"proxy forbidden", `123:fixture`, 403, false},
		{"contradictory 429", `{"ok":true}`, 429, false},
		{"unknown server outcome", `{"ok":false}`, 502, false},
		{"invalid response", `123:fixture`, 200, false},
		{"missing outcome", `{}`, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if tc.status == 0 {
					return nil, &url.Error{URL: req.URL.String(), Err: errors.New("network")}
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {"0"}},
					Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			err := client.SendMessage(t.Context(), "123:fixture", -100123, "Проверка")
			_, rejected := errors.AsType[Rejection](err)
			if calls != 1 || err == nil || rejected != tc.rejected || strings.Contains(err.Error(), "123:fixture") {
				t.Fatalf("calls=%d, rejected=%t, error=%v", calls, rejected, err)
			}
		})
	}
}

func TestSendMessageDoesNotFollowRedirect(t *testing.T) {
	calls := 0
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "api.telegram.org" {
			t.Fatalf("unexpected host %s", req.URL.Host)
		}
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://example.invalid"}}, Body: http.NoBody}, nil
	})}}
	if err := client.SendMessage(t.Context(), "123:fixture", 42, "Проверка"); err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestSendMessageRateLimitRetryIsBounded(t *testing.T) {
	for _, tc := range []struct {
		name, header, body string
		secondStatus       int
		wantWait           time.Duration
		wantCalls          int
		wantOK, cancel     bool
		wantRejected       bool
	}{
		{name: "header seconds", header: "2", body: `{"ok":false}`, secondStatus: 200, wantWait: 2 * time.Second, wantCalls: 2, wantOK: true},
		{name: "Telegram parameters", body: `{"ok":false,"parameters":{"retry_after":3}}`, secondStatus: 200, wantWait: 3 * time.Second, wantCalls: 2, wantOK: true},
		{name: "both hints", header: "1", body: `{"ok":false,"parameters":{"retry_after":3}}`, secondStatus: 200, wantWait: 3 * time.Second, wantCalls: 2, wantOK: true},
		{name: "HTTP date", header: "Sat, 01 Jan 2000 00:00:04 GMT", body: `{"ok":false}`, secondStatus: 200, wantWait: 4 * time.Second, wantCalls: 2, wantOK: true},
		{name: "repeated 429", header: "1", body: `{"ok":false}`, secondStatus: 429, wantWait: time.Second, wantCalls: 2, wantRejected: true},
		{name: "ambiguous 429 must not dispatch again", header: "0", body: "unreadable", wantCalls: 1},
		{name: "missing rejection flag must not dispatch again", header: "0", body: `{}`, wantCalls: 1},
		{name: "ambiguous second attempt", header: "1", body: `{"ok":false}`, wantWait: time.Second, wantCalls: 2},
		{name: "missing hint", wantCalls: 1},
		{name: "invalid hint", header: "-1", wantCalls: 1},
		{name: "overflowing hint", header: "9223372036854775807", wantCalls: 1},
		{name: "over budget", header: "31", wantCalls: 1},
		{name: "canceled after explicit rejection", header: "2", body: `{"ok":false}`, wantCalls: 1, cancel: true, wantRejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				calls := 0
				client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					payload, err := io.ReadAll(req.Body)
					if err != nil || !strings.Contains(string(payload), "fixture message") {
						t.Fatalf("unexpected payload: %q, %v", payload, err)
					}
					if calls == 1 {
						if tc.cancel {
							time.AfterFunc(time.Second, cancel)
						}
						return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {tc.header}},
							Body: io.NopCloser(strings.NewReader(tc.body))}, nil
					}
					if time.Since(start) != tc.wantWait {
						t.Fatalf("retry delay = %s, want %s", time.Since(start), tc.wantWait)
					}
					if tc.secondStatus == 0 {
						return nil, errors.New("connection lost")
					}
					body := `{"ok":true}`
					if tc.secondStatus == http.StatusTooManyRequests {
						body = `{"ok":false}`
					}
					return &http.Response{StatusCode: tc.secondStatus, Header: http.Header{"Retry-After": {"1"}},
						Body: io.NopCloser(strings.NewReader(body))}, nil
				})}}
				err := client.SendMessage(ctx, "123:fixture", 42, "fixture message")
				_, rejected := errors.AsType[Rejection](err)
				if calls != tc.wantCalls || (err == nil) != tc.wantOK || rejected != tc.wantRejected {
					t.Fatalf("calls=%d want=%d rejected=%t want=%t err=%v", calls, tc.wantCalls, rejected, tc.wantRejected, err)
				}
				if tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled retry returned %v", err)
				}
			})
		})
	}
}
