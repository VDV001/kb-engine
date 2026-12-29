package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/adapter/mpstats"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
)

func TestServiceDiagnostics(t *testing.T) {
	const base = "https://private.invalid/private-path"
	const key = "private-key"
	for _, tc := range []struct {
		name   string
		status int
		cause  error
		want   string
	}{
		{"authentication", 401, nil, "ключ"},
		{"access", 403, nil, "403"},
		{"dns", 0, &net.DNSError{Name: "private-host", Err: "private-detail"}, "DNS"},
		{"tls", 0, &tls.CertificateVerificationError{Err: errors.New("private-cert")}, "TLS"},
		{"timeout", 0, context.DeadlineExceeded, "ответ"},
		{"offline", 0, errors.New("private-detail"), "подключ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Body != nil {
					_ = r.Body.Close()
				}
				if tc.cause != nil {
					return nil, tc.cause
				}
				return wbFixtureResponse(tc.status, `{"message":"private-body","error":{"message":"private-body"}}`), nil
			})}
			ctx := t.Context()
			seller := ozon.Client{BaseURL: base, ClientID: "42", Key: key, HTTP: client}
			_, ozErr := seller.Stocks(ctx)
			analytics := mpstats.Client{BaseURL: base, Token: key, HTTP: client}
			_, mpErr := analytics.Limits(ctx)
			mcp := mpstats.MCP{URL: base, Token: key, HTTP: client, SingleAttempt: true}
			_, mcpErr := mcp.Card(ctx, 1234)
			_, modelErr := (llm.Client{BaseURL: base, Key: key, Model: "fixture", HTTP: client}).Complete(ctx, nil, nil)
			if ozErr == nil || mpErr == nil || mcpErr == nil || modelErr == nil {
				t.Fatal("failure accepted")
			}
			if tc.status != 0 {
				for _, pair := range []struct{ got, auth, denied error }{
					{ozErr, ozon.ErrUnauthorized, ozon.ErrForbidden},
					{mpErr, mpstats.ErrUnauthorized, mpstats.ErrForbidden},
					{mcpErr, mpstats.ErrUnauthorized, mpstats.ErrForbidden},
					{modelErr, llm.ErrUnauthorized, llm.ErrForbidden},
				} {
					if errors.Is(pair.got, pair.auth) != (tc.status == 401) || errors.Is(pair.got, pair.denied) != (tc.status == 403) {
						t.Fatal("wrong access error")
					}
				}
			}
			settings, tokens, _ := newServerSettings(t)
			row, err := settings.AddOzon("fixture", "42", key, false)
			if err != nil {
				t.Fatal("could not configure fixture cabinet")
			}
			settings.cfg.Chat = desktopconfig.Chat{URL: "https://ai-gateway.vercel.sh/v1", Model: "fixture"}
			tokens.m[chatKeyAccount] = key
			day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			_, loadErr := settings.ozonShop(ctx, base, client, row.ID, day, nil)
			_, _, spanErr := mpstatsSpan(ctx, analytics, "fixture", day, day)
			if loadErr == nil || spanErr == nil {
				t.Fatal("load unexpectedly succeeded")
			}
			notes := map[string]string{
				"saved model":    settings.checkModel(ctx, settings.cfg.Chat, client).Note,
				"seller check":   checkOzon(ctx, seller, "test", errOzonSellerKeyDeactivated.Error()).Note,
				"seller load":    loadErr.Error(),
				"MPStats check":  checkMPStatsCredentials(ctx, checkEndpoints{MPStats: base, HTTP: client}, key).Note,
				"MPStats action": spanErr.Error(),
				"MPStats MCP":    mpstatsMessage(mcpErr),
				"chat":           chatError(modelErr),
				"catalog":        checkOpenAI(ctx, base, key, client, "модель").Note,
				"draft":          probeModel(ctx, "https://openrouter.ai/api/v1", "test", key, client).Note,
			}
			for action, note := range notes {
				if strings.Contains(note, "private") || strings.Contains(note, "Authorization") {
					t.Errorf("%s leaked request details", action)
					continue
				}
				if !strings.Contains(note, tc.want) || tc.status == 403 && strings.Contains(note, "ключ") {
					t.Errorf("%s: %q, want %q", action, note, tc.want)
				}
			}
		})
	}
}

func TestServiceAccessActions(t *testing.T) {
	if !stopsAll(mpstats.ErrForbidden) || stopsAll(mpstats.ErrNotFound) {
		t.Fatal("MPStats batch stop condition")
	}
	for note, want := range map[string]string{
		economyErr("test", ozon.ErrForbidden):              "Финансы",
		returnsErr("test", ozon.ErrForbidden):              "возврат",
		transitWarning(1, 0, ozon.ErrForbidden):            "доступ",
		managementOzonLoadError(ozon.ErrForbidden).Error(): "403",
		comparisonFailure(403, llm.ErrForbidden):           "403",
	} {
		if !strings.Contains(note, want) || strings.Contains(note, "не принял") {
			t.Errorf("access: %q", note)
		}
	}
	for _, note := range []string{economyErr("test", ozon.ErrUnauthorized), returnsErr("test", ozon.ErrUnauthorized)} {
		if !strings.Contains(note, "не принял") {
			t.Errorf("authentication: %q", note)
		}
	}
}

func TestServiceDiagnosticsPreserveKnownRefusals(t *testing.T) {
	const privateData = "private-detail"
	var calls int
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		calls++
		switch calls {
		case 1:
			return wbFixtureResponse(200, `{"jsonrpc":"2.0","id":1,"result":{}}`), nil
		case 2:
			return wbFixtureResponse(202, ""), nil
		case 3:
			body := `{"jsonrpc":"2.0","id":2,"result":{"isError":true,"content":[{"type":"text","text":"Ошибка: лимит тарифа исчерпан. ` + privateData + `"}]}}`
			return wbFixtureResponse(200, body), nil
		default:
			t.Fatalf("MPStats quota should stop the operation, call %d", calls)
			return nil, nil
		}
	})}
	mcp := mpstats.MCP{URL: "https://private.invalid/mcp", Token: privateData, HTTP: client}
	_, err := mcp.SearchStats(t.Context(), 1234, time.Now(), time.Now())
	if !errors.Is(err, mpstats.ErrQuota) {
		t.Fatalf("MPStats quota: %v", err)
	}
	note := mpstatsMessage(err)
	if !strings.Contains(note, "лимит") || strings.Contains(note, privateData) {
		t.Errorf("MPStats quota note: %q", note)
	}
	note = economyErr("fixture", fmt.Errorf("%w: %s", ozon.ErrCurrency, privateData))
	if !strings.Contains(note, "не в рублях") || strings.Contains(note, privateData) {
		t.Errorf("Ozon currency note: %q", note)
	}
}
