package main

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/mpstats"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
	"github.com/daniil/kb-engine/internal/adapter/ozonads"
)

type routeProbeTarget struct {
	service string
	address string
}

type routeProbeResult struct {
	Service string `json:"service"`
	HTTP    int    `json:"http,omitzero"`
	Error   string `json:"error,omitempty"`
	Millis  int64  `json:"milliseconds"`
}

func runNetworkProbe(ctx context.Context, out io.Writer, transport http.RoundTripper) error {
	return probeNetworkRoutes(ctx, out, transport, []routeProbeTarget{
		{"контроль", "https://example.com/"},
		{"Ozon Seller", ozon.DefaultURL},
		{"Ozon Performance", ozonads.DefaultURL},
		{"MPStats REST", mpstats.DefaultURL},
		{"MPStats MCP", mpstats.MCPURL},
		{"Vercel AI Gateway", pricesURL + "/models"},
		{"OpenRouter", openRouterURL + "/models"},
	})
}

// A response, including a refusal, confirms HTTP reachability only. This
// check never submits an operation or includes any provider credentials.
func probeNetworkRoutes(ctx context.Context, out io.Writer, transport http.RoundTripper, targets []routeProbeTarget) error {
	client := &http.Client{
		Transport: transport,
		Timeout:   6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	results := make([]routeProbeResult, len(targets))
	var workers sync.WaitGroup
	for i, target := range targets {
		workers.Go(func() {
			started := time.Now()
			result := routeProbeResult{Service: target.service}
			req, err := http.NewRequestWithContext(ctx, http.MethodHead, target.address, nil)
			if err != nil {
				result.Error = "не удалось подготовить проверку адреса"
			} else if resp, err := client.Do(req); err != nil {
				result.Error = cmp.Or(networkNote(err), "не удалось получить HTTP-ответ")
			} else {
				result.HTTP = resp.StatusCode
				_ = resp.Body.Close()
			}
			result.Millis = time.Since(started).Milliseconds()
			results[i] = result
		})
	}
	workers.Wait()
	if err := json.MarshalWrite(out, results, jsontext.WithIndent("  ")); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	var failed int
	for _, result := range results {
		if result.HTTP == 0 {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("DVK: HTTP-ответ не получен для %d из %d адресов", failed, len(results))
	}
	return nil
}
