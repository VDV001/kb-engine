package main

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/mpstats"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestDraftResearchUsesMPStatsCardWithoutANiche(t *testing.T) {
	var tools []string
	source := mpstats.MCP{
		URL: "https://mpstats.example.test/mcp",
		HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			var message struct {
				Method string `json:"method"`
				Params struct {
					Name      string `json:"name"`
					Arguments struct {
						SKU    int64  `json:"sku"`
						Report string `json:"report"`
					} `json:"arguments"`
				} `json:"params"`
			}
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(body, &message); err != nil {
				return nil, err
			}
			var reply string
			switch message.Method {
			case "initialize":
				reply = `{"jsonrpc":"2.0","id":1,"result":{}}`
			case "notifications/initialized":
			case "tools/call":
				tools = append(tools, message.Params.Name)
				if message.Params.Arguments.SKU != 42 || message.Params.Arguments.Report != "full" {
					t.Errorf("card request = %+v", message.Params.Arguments)
				}
				reply = `{"jsonrpc":"2.0","id":2,"result":{"content":[{"text":"{\"name\":\"Fixture analog\",\"brand\":\"Fixture brand\",\"seller\":{\"name\":\"Fixture seller\"},\"photo\":{\"count\":3}}"}]}}`
			default:
				t.Fatalf("unexpected MPStats method %q", message.Method)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(reply))}, nil
		})},
	}
	f := &folderSettings{}
	got, err := markets.DraftResearch(t.Context(), "42", "", "", func() (markets.DraftResearchSource, error) {
		return f.draftResearchSource(source, "fixture"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []markets.DraftAnalog{{SKU: "42", Title: "Fixture analog", Brand: "Fixture brand", Seller: "Fixture seller", Photos: 3}}
	if got.Niche != "" || got.Note == "" || !slices.Equal(got.Items, want) {
		t.Errorf("draft research = %+v, want a partial card: %+v", got, want)
	}
	if !slices.Equal(tools, []string{"ozon_sku"}) {
		t.Errorf("draft tool calls = %v, want one card call and no niche request", tools)
	}
	if _, err := readTitleCard(t.Context(), source, 42); err == nil {
		t.Error("title checks still require a niche")
	}
}

func TestDraftResearchFailureBoundaries(t *testing.T) {
	for _, tc := range []struct{ mode, note string }{
		{"delay", ""}, {"timeout", "время"}, {"dropped", "соединение"}, {"body", "время"}, {"refused", "ключ"}, {"unknown", "ответ"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var reports int
				transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
					var msg struct {
						Method string `json:"method"`
						Params struct {
							Name string `json:"name"`
						} `json:"params"`
					}
					if json.UnmarshalRead(r.Body, &msg) != nil {
						t.Fatal("decode")
					}
					if msg.Method == "initialize" {
						return wbFixtureResponse(200, `{"id":1,"result":{}}`), nil
					}
					if msg.Method == "notifications/initialized" {
						return wbFixtureResponse(202, ""), nil
					}
					if msg.Params.Name == "ozon_sku" {
						return wbFixtureResponse(200, `{"id":2,"result":{"content":[{"text":"{\"name\":\"Sample\",\"niche\":{\"name\":\"Clothing\"}}"}]}}`), nil
					}
					reports++
					switch tc.mode {
					case "delay":
						time.Sleep(75 * time.Second)
						return wbFixtureResponse(200, `{"id":2,"result":{"content":[{"text":"{\"data\":[{\"id\":19,\"name\":\"Other\"}]}"}]}}`), nil
					case "timeout":
						<-r.Context().Done()
						return nil, r.Context().Err()
					case "dropped":
						return nil, io.ErrUnexpectedEOF
					case "body":
						return &http.Response{StatusCode: 200, Body: io.NopCloser(iotest.ErrReader(context.DeadlineExceeded))}, nil
					case "refused":
						return wbFixtureResponse(403, "private-detail"), nil
					default:
						return wbFixtureResponse(200, `{"id":2,"result":{"isError":true,"content":[{"text":"private-detail"}]}}`), nil
					}
				})
				m := mpstats.MCP{URL: "https://example.test/mcp", Token: "fixture", HTTP: &http.Client{Timeout: 90 * time.Second, Transport: transport}}
				f := &folderSettings{}
				got, err := markets.DraftResearch(t.Context(), "42", "", "", func() (markets.DraftResearchSource, error) { return f.draftResearchSource(m, "fixture"), nil })
				if err != nil || reports != 1 || len(got.Items) < 1 || got.Items[0].Title != "Sample" {
					t.Fatalf("partial result or request count: %d reports, %d rows", reports, len(got.Items))
				}
				if tc.mode == "delay" && (len(got.Items) != 2 || got.Note != "") {
					t.Fatal("delayed success lost")
				}
				if !strings.Contains(got.Note, tc.note) || strings.Contains(got.Note, "private-detail") {
					t.Fatal("incorrect or unsafe note")
				}
			})
		})
	}
}

func TestDraftResearchOtherClientsRetainRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts int
		m := mpstats.MCP{URL: "https://example.test/mcp", Token: "fixture", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var msg struct {
				Method string `json:"method"`
			}
			if json.UnmarshalRead(r.Body, &msg) != nil {
				t.Fatal("invalid request")
			}
			switch msg.Method {
			case "initialize":
				return wbFixtureResponse(200, `{"id":1,"result":{}}`), nil
			case "notifications/initialized":
				return wbFixtureResponse(202, ""), nil
			default:
				attempts++
				if attempts == 1 {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(iotest.ErrReader(context.DeadlineExceeded))}, nil
				}
				return wbFixtureResponse(200, `{"id":2,"result":{"content":[{"text":"{\"name\":\"Sample\"}"}]}}`), nil
			}
		})}}
		c, e := m.Card(t.Context(), 42)
		if e != nil || c.Name != "Sample" || attempts != 2 {
			t.Fatalf("retry: %d", attempts)
		}
	})
}
