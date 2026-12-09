package main

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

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
