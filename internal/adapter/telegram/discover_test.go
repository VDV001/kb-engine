package telegram

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"encoding/json/v2"
)

func TestDiscoverChats(t *testing.T) {
	calls := 0
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodPost || req.URL.String() != "https://api.telegram.org/bot123:fixture/getUpdates" ||
			req.Header.Get("Content-Type") != "application/json" {
			t.Fatal("unexpected discovery request")
		}
		var payload map[string]int
		if err := json.UnmarshalRead(req.Body, &payload); err != nil || len(payload) != 2 || payload["limit"] != 100 {
			t.Fatal("unexpected discovery payload")
		}
		if timeout, ok := payload["timeout"]; !ok || timeout != 0 {
			t.Fatal("expected short polling")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":[
			{"message":{"text":"hello","chat":{"id":42,"type":"private","first_name":"Daniil"}}},
			{"message":{"text":"/start payload","chat":{"id":42,"type":"private","first_name":"Daniil","last_name":"V"}}},
			{"message":{"text":"/start","chat":{"id":42,"type":"private","first_name":"Daniil"}}},
			{"message":{"text":"/start@fixture_bot","chat":{"id":-123,"type":"group","title":"Team"}}},
			{"message":{"text":"/start","chat":{"id":-1001234567890123,"type":"supergroup","title":"Super"}}},
			{"message":{"text":"/starter","chat":{"id":3,"type":"private"}}},
			{"message":{"text":"/start@","chat":{"id":4,"type":"private"}}},
			{"message":{"text":"hello /start","chat":{"id":5,"type":"private"}}},
			{"message":{"text":" /start","chat":{"id":6,"type":"private"}}},
			{"message":{"text":"/start","chat":{"id":7,"type":"channel"}}},
			{"edited_message":{"text":"/start","chat":{"id":8,"type":"private"}}},
			{"message":{"text":"/start","chat":{"type":"private"}}},
			{"message":{"text":"/start","chat":{"id":9,"type":"private","username":"fixture"}}},
			{"message":{"text":"/start","chat":{"id":10,"type":"private"}}}
		]}`))}, nil
	})}}
	got, err := client.DiscoverChats(t.Context(), "123:fixture")
	want := []ChatDestination{
		{ID: "42", Title: "Daniil V", Type: "private"},
		{ID: "-123", Title: "Team", Type: "group"},
		{ID: "-1001234567890123", Title: "Super", Type: "supergroup"},
		{ID: "9", Title: "@fixture", Type: "private"},
		{ID: "10", Title: "10", Type: "private"},
	}
	if err != nil || calls != 1 || !slices.Equal(got, want) {
		t.Fatalf("discovery = %+v, calls=%d, error=%v", got, calls, err)
	}
}

func TestDiscoverChatsEmpty(t *testing.T) {
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":[]}`))}, nil
	})}}
	got, err := client.DiscoverChats(t.Context(), "123:fixture")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("expected empty discovery, error=%v", err)
	}
}

func TestDiscoverChatsErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{name: "network"},
		{name: "redirect", status: 307},
		{name: "http", status: 409, body: `{"ok":false,"description":"123:fixture"}`},
		{name: "rejection", status: 200, body: `{"ok":false,"description":"123:fixture"}`},
		{name: "malformed", status: 200, body: `123:fixture`},
		{name: "missing result", status: 200, body: `{"ok":true}`},
		{name: "oversized", status: 200, body: `{"ok":true,"result":[]}` + strings.Repeat(" ", maxDiscoveryResponse)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if tc.status == 0 {
					return nil, errors.New(req.URL.String())
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://example.invalid"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			got, err := client.DiscoverChats(t.Context(), "123:fixture")
			if got != nil || err == nil || calls != 1 || strings.Contains(err.Error(), "123:fixture") || strings.Contains(err.Error(), "https://") {
				t.Fatal("expected safe discovery failure with one request")
			}
		})
	}
}

func TestDiscoverChatsInvalidToken(t *testing.T) {
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid token must not make a request")
		return nil, nil
	})}}
	if _, err := client.DiscoverChats(t.Context(), "invalid fixture"); err == nil || strings.Contains(err.Error(), "invalid fixture") {
		t.Fatal("expected safe token validation error")
	}
}
