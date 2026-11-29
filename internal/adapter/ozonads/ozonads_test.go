package ozonads

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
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
