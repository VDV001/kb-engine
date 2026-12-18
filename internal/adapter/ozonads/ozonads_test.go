package ozonads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestCampaignsReadsOnlyCPC(t *testing.T) {
	t.Parallel()
	var requests []string
	c := Client{ClientID: "client", Secret: "secret", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Method+" "+req.URL.Path)
		switch req.URL.Path {
		case "/api/client/token":
			var input map[string]string
			if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
				return nil, err
			}
			if input["client_id"] != "client" || input["client_secret"] != "secret" || input["grant_type"] != "client_credentials" {
				t.Fatalf("unsupported auth payload: %v", input)
			}
			return response(200, `{"access_token":"bearer-value","token_type":"Bearer","expires_in":1800}`), nil
		case "/api/client/campaign":
			if req.Header.Get("Authorization") != "Bearer bearer-value" {
				t.Fatal("missing bearer authorization")
			}
			return response(200, `{"list":[{"id":"42","title":"CPC","state":"CAMPAIGN_STATE_RUNNING","advObjectType":"SKU","paymentType":"CPC"},{"id":"43","title":"Other","advObjectType":"BANNER","paymentType":"CPM"},{"id":"44","title":"CPM","advObjectType":"SKU","paymentType":"CPM"}]}`), nil
		default:
			t.Fatalf("unexpected endpoint: %s", req.URL.Path)
			return nil, nil
		}
	})}}
	list, err := c.Campaigns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(requests, []string{"POST /api/client/token", "GET /api/client/campaign"}) {
		t.Fatalf("unexpected requests: %v", requests)
	}
	if len(list) != 1 || list[0].ID != "42" || list[0].Title != "CPC" || list[0].State != "CAMPAIGN_STATE_RUNNING" {
		t.Fatalf("unexpected campaigns: %+v", list)
	}
}

func TestReportDownloadsCSV(t *testing.T) {
	t.Parallel()
	var requests []string
	c := Client{ClientID: "client", Secret: "secret", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Method+" "+req.URL.Path)
		if req.URL.Host != "api-performance.ozon.ru" {
			t.Fatalf("unexpected host: %s", req.URL.Host)
		}
		if req.URL.Path != "/api/client/token" && req.Header.Get("Authorization") != "Bearer access" {
			t.Fatalf("missing authorization on %s", req.URL.Path)
		}
		switch req.URL.Path {
		case "/api/client/token":
			return response(200, `{"access_token":"access"}`), nil
		case "/api/client/statistics":
			var payload struct {
				Campaigns []string
				DateFrom  string
				DateTo    string
				GroupBy   string
			}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				return nil, err
			}
			if !slices.Equal(payload.Campaigns, []string{"42"}) || payload.DateFrom != "2026-10-01" || payload.DateTo != "2026-10-03" || payload.GroupBy != "NO_GROUP_BY" {
				t.Fatalf("invalid report request: %+v", payload)
			}
			return response(200, `{"UUID":"job-42"}`), nil
		case "/api/client/statistics/job-42":
			if len(requests) == 3 {
				return response(200, `{"state":"IN_PROGRESS"}`), nil
			}
			return response(200, `{"state":"OK","link":"https://untrusted.invalid/report"}`), nil
		case "/api/client/statistics/report":
			if req.URL.Query().Get("UUID") != "job-42" {
				t.Fatal("missing report id")
			}
			return response(200, "\uFEFF; Кампания №42\r\n"+
				"sku;Название товара;Показы;Клики;Расход, Р, с НДС;Заказы;Выручка, Р;Заказы модели\r\n"+
				"123;Тестовый товар;1\u202F200;34;120,50;2;1 000,10;9\r\n"+
				"Всего;;1\u202F200;34;120,50;2;1 000,10;9\r\n"), nil
		default:
			t.Fatalf("unexpected endpoint: %s", req.URL.Path)
			return nil, nil
		}
	})}}
	rows, err := c.Report(t.Context(), "42", "2026-10-01", "2026-10-03")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	row := rows[0]
	if row.SKU != "123" || row.Impressions != 1200 || row.Clicks != 34 || row.Orders != 2 || row.Spend.Kopecks() != 12050 || row.Sales.Kopecks() != 100010 {
		t.Fatalf("unexpected row: %+v", row)
	}
	if len(requests) != 5 {
		t.Fatalf("expected one retry and one download: %v", requests)
	}
}

func TestReportRejectsInvalidPeriod(t *testing.T) {
	t.Parallel()
	c := Client{HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("request sent before checking dates: %s", req.URL)
		return nil, nil
	})}}
	for _, dates := range [][2]string{{"2026-10-03", "2026-10-01"}, {"2026-10-01", "2026-12-02"}, {"2026-10-1", "2026-10-03"}, {"", ""}} {
		if _, err := c.Report(t.Context(), "42", dates[0], dates[1]); !errors.Is(err, ErrInvalidPeriod) {
			t.Errorf("period %v: %v", dates, err)
		}
	}
}

func TestAuthorizationErrorsAndRedirect(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code int
		want error
	}{{http.StatusUnauthorized, ErrUnauthorized}, {http.StatusForbidden, ErrForbidden}, {http.StatusTemporaryRedirect, ErrRedirect}} {
		c := Client{ClientID: "client", Secret: "private-secret", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "api-performance.ozon.ru" {
				t.Fatalf("credentials left the API host: %s", req.URL.Host)
			}
			r := response(tc.code, "private-secret")
			r.Header.Set("Location", "https://untrusted.invalid/")
			return r, nil
		})}}
		_, err := c.Campaigns(t.Context())
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private-secret") {
			t.Errorf("HTTP %d: %v", tc.code, err)
		}
	}
}

func TestResumeReportTimeoutAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var id string
		var submits, polls int
		ready, blocked := false, false
		c := Client{ClientID: "client", Secret: "secret", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/api/client/token":
				return response(200, `{"access_token":"access"}`), nil
			case "/api/client/statistics":
				submits++
				return response(200, `{"UUID":"job-42"}`), nil
			case "/api/client/statistics/job-42":
				polls++
				if blocked {
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				if ready {
					return response(200, `{"state":"OK"}`), nil
				}
				return response(200, `{"state":"IN_PROGRESS"}`), nil
			case "/api/client/statistics/report":
				if req.URL.Query().Get("UUID") != id {
					t.Fatal("wrong report UUID")
				}
				return response(200, "SKU;Показы;Клики;Расход;Заказы;Выручка\n123;10;1;2;1;10\n"), nil
			default:
				t.Fatalf("unexpected endpoint: %s", req.URL.Path)
				return nil, nil
			}
		})}}
		save := func(value string) error { id = value; return nil }
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := c.ResumeReport(ctx, "42", "2026-10-01", "2026-10-01", id, save); !errors.Is(err, ErrPreparing) || id != "job-42" {
			t.Fatalf("pending: %q, %v", id, err)
		}
		if _, err := c.ResumeReport(t.Context(), "42", "2026-10-01", "2026-10-01", id, save); !errors.Is(err, ErrPreparing) {
			t.Fatalf("second pending check: %v", err)
		}
		blocked = true
		requestCtx, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		if _, err := c.ResumeReport(requestCtx, "42", "2026-10-01", "2026-10-01", id, save); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrPreparing) {
			t.Fatalf("transport timeout must be distinguished from preparing: %v", err)
		}
		blocked = false
		ready = true
		rows, err := c.ResumeReport(t.Context(), "42", "2026-10-01", "2026-10-01", id, save)
		if err != nil || len(rows) != 1 || submits != 1 || polls != 5 {
			t.Fatalf("resume: rows=%v, submits=%d, polls=%d, err=%v", rows, submits, polls, err)
		}
	})
}

func TestRecoverReportMatchesExactRequestAndCreationTime(t *testing.T) {
	t.Parallel()
	const from, to = "2026-10-01", "2026-10-03"
	created := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	item := func(id, kind, campaign, start, end, group string, at time.Time) string {
		return fmt.Sprintf(`{"meta":{"UUID":%q,"kind":%q,"createdAt":%q,"request":{"campaigns":[%q],"dateFrom":%q,"dateTo":%q,"groupBy":%q}}}`, id, kind, at.Format(time.RFC3339), campaign, start, end, group)
	}
	exact := item("exact", "STATS", "42", from, to, "NO_GROUP_BY", created.Add(time.Second))
	noise := []string{
		item("older", "STATS", "42", from, to, "NO_GROUP_BY", created.Add(-time.Second)),
		item("later", "STATS", "42", from, to, "NO_GROUP_BY", created.Add(time.Minute)),
		item("other-campaign", "STATS", "43", from, to, "NO_GROUP_BY", created),
		item("other-period", "STATS", "42", from, from, "NO_GROUP_BY", created),
		item("other-group", "STATS", "42", from, to, "DATE", created),
		item("other-kind", "VIDEO", "42", from, to, "NO_GROUP_BY", created),
	}
	for _, tc := range []struct {
		name   string
		extras []string
		want   string
	}{
		{"unique", []string{exact}, "exact"},
		{"missing", nil, ""},
		{"ambiguous", []string{exact, item("another", "STATS", "42", from, to, "NO_GROUP_BY", created.Add(2*time.Second))}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := append(slices.Clone(noise), tc.extras...)
			c := Client{ClientID: "account", Secret: "fixture", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/api/client/token":
					return response(200, `{"access_token":"account-token"}`), nil
				case "/api/client/statistics/externallist":
					if req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer account-token" || req.URL.Query().Get("page") != "1" {
						t.Fatal("wrong recovery request")
					}
					return response(200, fmt.Sprintf(`{"total":"%d","items":[%s]}`, len(items), strings.Join(items, ","))), nil
				default:
					t.Fatalf("unexpected request: %s", req.URL.Path)
					return nil, nil
				}
			})}}
			got, err := c.RecoverReport(t.Context(), "42", from, to, created)
			if got != tc.want || (tc.want == "" && !errors.Is(err, ErrPreparing)) || (tc.want != "" && err != nil) {
				t.Fatalf("recovered %q, err=%v, want %q", got, err, tc.want)
			}
		})
	}
}
