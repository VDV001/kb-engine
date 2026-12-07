package telegram

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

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

func TestSendMessageRedactsTransportAndTelegramErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"network", "", 0}, {"rejected", `{"ok":false,"description":"123:fixture"}`, 200},
		{"http", `{"ok":true}`, 429}, {"invalid response", `123:fixture`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if tc.status == 0 {
					return nil, &url.Error{URL: req.URL.String(), Err: errors.New("network")}
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			err := client.SendMessage(t.Context(), "123:fixture", -100123, "Проверка")
			if err == nil || strings.Contains(err.Error(), "123:fixture") {
				t.Fatalf("unexpected error: %v", err)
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
