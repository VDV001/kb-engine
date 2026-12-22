package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

func imageChatFixture(t *testing.T) *App {
	t.Helper()
	settings, _, _ := newServerSettings(t)
	if err := settings.setImageSettings("https://ai-gateway.vercel.sh/v1", "bytedance/seedream-4.5", "fixture-key"); err != nil {
		t.Fatal(err)
	}
	return &App{ctx: t.Context(), settings: settings}
}

func TestChatImageOnce(t *testing.T) {
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 6, 8))); err != nil {
		t.Fatal(err)
	}
	chatTestPNG := base64.StdEncoding.EncodeToString(buffer.Bytes())
	app := imageChatFixture(t)
	calls := &memCalls{}
	requests := 0
	offer, err := app.ChatImageOffer()
	if err != nil || offer.Provider != "ai-gateway.vercel.sh" || offer.Ticket == "" {
		t.Fatal("missing offer")
	}
	input := chatImageRequest{Ticket: offer.Ticket, Prompt: "Учебный пейзаж", Size: "2048x2048"}
	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		var fields map[string]any
		if err := json.UnmarshalRead(req.Body, &fields); err != nil {
			t.Fatal(err)
		}
		if req.Header.Get("Authorization") != "Bearer fixture-key" || fields["model"] != offer.Model || fields["size"] != input.Size || fields["prompt"] != input.Prompt {
			t.Fatal("wrong route")
		}
		if requests == 1 && (len(fields) != 4 || req.URL.Path != "/v1/images/generations") {
			t.Fatal("unexpected context")
		}
		if requests == 2 && (len(fields) != 5 || fields["images"] == nil || req.URL.Path != "/v1/images/edits") {
			t.Fatal("expected edit only")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"usage":{"cost":"0.04"},"data":[{"b64_json":"` + chatTestPNG + `"}]}`))}, nil
	})}
	result, err := app.createChatImage(input, httpClient, calls)
	if err != nil || result.Cost != "0.04" || result.Provider != offer.Provider || result.Model != offer.Model {
		t.Fatalf("generation: %v", err)
	}
	if _, err = app.createChatImage(input, httpClient, calls); err == nil {
		t.Fatal("replayed ticket")
	}
	next, err := app.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	input.Ticket = next.Ticket
	input.Reference = result.Data
	input.Size = "1728x2304"
	if _, err = app.createChatImage(input, httpClient, calls); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(calls.calls) != 2 || !calls.calls[0].Billed() {
		t.Fatal("incorrect billing")
	}
}
func TestChatImageRefusals(t *testing.T) {
	app := imageChatFixture(t)
	calls := &memCalls{}
	sent := 0
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		sent++
		return nil, errors.New("private-response-detail")
	})}
	offer, err := app.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	if err = app.settings.setImageSettings("https://ai-gateway.vercel.sh/v1", offer.Model, "replacement"); err != nil {
		t.Fatal(err)
	}
	input := chatImageRequest{Ticket: offer.Ticket, Prompt: "x", Size: "2048x2048"}
	if _, err = app.createChatImage(input, hc, calls); err == nil {
		t.Fatal("used a different key")
	}
	for _, bad := range []chatImageRequest{
		{Prompt: "  "}, {Prompt: "x", Size: "1x1"}, {Prompt: "x", Reference: "https://example.invalid/ref.png"},
		{Prompt: "x", Reference: "data:image/png;base64,PHN2Zy8+"},
		{Prompt: "x", Reference: "data:image/png;base64,iVBORw0KGgo="},
	} {
		v, err := app.ChatImageOffer()
		if err != nil {
			t.Fatal(err)
		}
		bad.Ticket = v.Ticket
		if _, err = app.createChatImage(bad, hc, calls); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if sent != 0 || len(calls.calls) != 0 {
		t.Fatal("charged invalid request")
	}
	offer, err = app.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	input.Ticket = offer.Ticket
	for range 2 {
		if _, err := app.createChatImage(input, hc, calls); err == nil || strings.Contains(err.Error(), "private-response-detail") {
			t.Fatal("unexpected success or leak")
		}
	}
	if sent != 1 || len(calls.calls) != 1 || !calls.calls[0].Failed() {
		t.Fatal("retry or missing failure")
	}
}

func TestChatImageConcurrentSubmission(t *testing.T) {
	app := imageChatFixture(t)
	offer, err := app.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	in := chatImageRequest{Prompt: "test", Ticket: offer.Ticket, Size: "1728x2304"}
	calls := &memCalls{}
	entered, release := make(chan struct{}), make(chan struct{})
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return &http.Response{StatusCode: 402, Body: io.NopCloser(strings.NewReader("private details"))}, nil
	})}
	done := make(chan error, 1)
	go func() { _, err := app.createChatImage(in, client, calls); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("no request: %v", err)
	}
	_, duplicate := app.createChatImage(in, client, calls)
	_, busy := app.ChatImageOffer()
	close(release)
	refusal := <-done
	if !errors.Is(duplicate, errImageBusy) || !errors.Is(busy, errImageBusy) || refusal == nil || strings.Contains(refusal.Error(), "private") || len(calls.calls) != 1 {
		t.Fatal("duplicate, unredacted or unrecorded request")
	}
}

func TestChatImageCorruptPaidResult(t *testing.T) {
	app := imageChatFixture(t)
	offer, err := app.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	calls := &memCalls{}
	hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"usage":{"cost":"0.04"},"data":[{"b64_json":"iVBORw0KGgo="}]}`))}, nil
	})}
	result, err := app.createChatImage(chatImageRequest{Ticket: offer.Ticket, Prompt: "test"}, hc, calls)
	if err == nil || result.Data != "" {
		t.Error("corrupt PNG accepted")
	}
	if len(calls.calls) != 1 || !calls.calls[0].Failed() || !calls.calls[0].Billed() || calls.calls[0].Cost() != 40_000_000_000 {
		t.Fatal("failure or charge not recorded")
	}
}

func TestChatImageGatewayFailures(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{401, "image:key"}, {403, "image:key"}, {402, "image:credit"},
		{429, "image:rate"}, {0, "image:unconfirmed"}, {503, "image:unconfirmed"},
	} {
		app := imageChatFixture(t)
		offer, err := app.ChatImageOffer()
		if err != nil {
			t.Fatal(err)
		}
		calls := &memCalls{}
		requests := 0
		hc := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			requests++
			if tc.status == 0 {
				return nil, context.DeadlineExceeded
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("private gateway detail"))}, nil
		})}
		input := chatImageRequest{Ticket: offer.Ticket, Prompt: "test"}
		if _, err := app.createChatImage(input, hc, calls); err == nil || err.Error() != tc.code {
			t.Errorf("status %d: expected %s", tc.status, tc.code)
		}
		if _, err := app.createChatImage(input, hc, calls); err == nil || requests != 1 || len(calls.calls) != 1 || !calls.calls[0].Failed() || calls.calls[0].Billed() {
			t.Errorf("status %d: replay or incorrect accounting", tc.status)
		}
	}
}

func TestChatImageResolution(t *testing.T) {
	a := imageChatFixture(t)
	offer, err := a.ChatImageOffer()
	if err != nil || offer.Profile == "" || strings.Join(offer.Resolutions, ",") != "2K,4K" {
		t.Fatal("missing route or resolutions")
	}
	log := &memCalls{}
	called := 0
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		called++
		var data map[string]any
		if json.UnmarshalRead(r.Body, &data) != nil || data["size"] != "4096x4096" {
			t.Fatal("wrong resolution")
		}
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	req := chatImageRequest{Ticket: offer.Ticket, Prompt: "sample", Size: "2048x2048", Resolution: "8K"}
	if _, err = a.createChatImage(req, hc, log); err == nil || called != 0 || len(log.calls) != 0 {
		t.Fatal("sent unsupported size")
	}
	offer, err = a.ChatImageOffer()
	if err != nil {
		t.Fatal(err)
	}
	req.Ticket, req.Resolution = offer.Ticket, "4K"
	if _, err = a.createChatImage(req, hc, log); err == nil || called != 1 || len(log.calls) != 1 {
		t.Fatal("unexpected calls")
	}
}
