package wildberries

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

var from = time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
var to = from.Add(7 * 24 * time.Hour)

func fakeClient(t *testing.T, endpoint string, run func(*http.Request) (*http.Response, error)) *Client {
	t.Helper()
	return &Client{Token: "secret-test-token", HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != endpoint || r.Method != http.MethodPost || r.Header.Get("Authorization") != "secret-test-token" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		return run(r)
	})}}
}

func decodeRequest(t *testing.T, r *http.Request, dst any) {
	t.Helper()
	if err := json.UnmarshalRead(r.Body, dst); err != nil {
		t.Fatal(err)
	}
}

func TestOrdersBaseTokenGuidesWithoutConsumingQuota(t *testing.T) {
	calls := 0
	client := &Client{
		Token: testAnalyticsToken("", 1, "first"),
		HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			var req orderRequest
			decodeRequest(t, r, &req)
			if r.URL.String() != DefaultAnalyticsURL || req.Pagination.Limit != 1 {
				t.Fatal("expected the one-position connection probe")
			}
			return response(http.StatusOK, `{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[]}}`), nil
		})},
	}
	if report, err := client.Orders(t.Context(), from, to); !errors.Is(err, ErrOrderFeedBase) || len(report.Rows) != 0 || calls != 0 {
		t.Fatalf("base token started a full load: calls=%d, error=%v", calls, err)
	}
	if err := client.ProbeOrders(t.Context(), from, to); err != nil || calls != 1 {
		t.Fatalf("initial probe: calls=%d, error=%v", calls, err)
	}
}

func TestOrders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		started := time.Now()
		c := fakeClient(t, DefaultAnalyticsURL, func(r *http.Request) (*http.Response, error) {
			var req orderRequest
			decodeRequest(t, r, &req)
			if req.SelectedPeriod.Start != from.Format(time.RFC3339) || req.SelectedPeriod.End != to.Format(time.RFC3339) || req.Pagination.Limit != orderLimit || req.Pagination.Offset != calls {
				t.Fatalf("bad request: %+v", req)
			}
			if (calls == 0 && req.Pagination.SnapshotTime != "") || (calls > 0 && req.Pagination.SnapshotTime != "2026-12-10T00:00:00Z") {
				t.Fatal("bad snapshot cursor")
			}
			if time.Since(started) != time.Duration(calls)*time.Minute {
				t.Fatal("missing rate gate")
			}
			calls++
			rows := "[]"
			if calls <= 2 {
				rows = fmt.Sprintf(`[{"nmId":123,"srid":"s%d","createdAt":"2026-12-03T08:00:00+03:00","updatedAt":"2026-12-05T00:00:00Z","status":"returnDefective","sellerPrice":100.01,"isB2b":false}]`, calls)
			}
			return response(200, `{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":`+rows+`}}`), nil
		})
		report, err := c.Orders(t.Context(), from, to)
		if err != nil || len(report.Rows) != 2 || calls != 3 || report.Currency != "RUB" {
			t.Fatalf("report=%+v err=%v calls=%d", report, err, calls)
		}
		row := report.Rows[0]
		if row.SRID != "s1" || row.Status != "returnDefective" || row.SellerPrice == nil || !row.SellerPrice.MinorUnitsKnown || row.SellerPrice.MinorUnits != 10001 || row.IsB2B == nil || *row.IsB2B || row.CancelType != nil {
			t.Fatalf("bad row: %+v", row)
		}
	})
}

func TestFinance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		started := time.Now()
		c := fakeClient(t, DefaultFinanceURL, func(r *http.Request) (*http.Response, error) {
			var req financeRequest
			decodeRequest(t, r, &req)
			if req.DateFrom != "2026-12-02T00:00:00" || req.DateTo != "2026-12-09T00:00:00" || req.Period != "weekly" || req.Limit != financeLimit || req.RRDID != int64(calls) {
				t.Fatalf("bad request: %+v", req)
			}
			if time.Since(started) != time.Duration(calls)*time.Minute {
				t.Fatal("missing rate gate")
			}
			calls++
			switch calls {
			case 1:
				return response(200, `[{"rrdId":1,"currency":"RUB","docTypeName":"Возврат","sellerOperName":"Возврат","srid":"s1","saleDt":"2026-12-02T00:00:00Z","rrDate":"2026-12-03","retailAmount":"367.01","forPay":"-376.99","deliveryService":"0","returnAmount":1,"ppvzSalesCommission":"23.74","rebillLogisticCost":"1.349","paymentSchedule":"-1.234"}]`), nil
			case 2:
				return response(200, `[{"rrdId":2,"currency":"KZT","sellerOperName":"Логистика","deliveryService":"12.30","deduction":null}]`), nil
			default:
				return response(204, ""), nil
			}
		})
		report, err := c.Finance(t.Context(), from, to)
		if err != nil || report.NoData || report.Period != "weekly" || len(report.Rows) != 2 || calls != 3 {
			t.Fatalf("report=%+v err=%v", report, err)
		}
		row := report.Rows[0]
		if *row.DocTypeName != "Возврат" || row.RetailAmount.MinorUnits != 36701 || row.ForPay.MinorUnits != -37699 || row.PPVZSalesCommission.MinorUnits != 2374 || row.DeliveryService == nil || !row.DeliveryService.MinorUnitsKnown || row.DeliveryService.MinorUnits != 0 || row.RebillLogisticCost.MinorUnitsKnown || row.RebillLogisticCost.Decimal != "1.349" || row.PaymentSchedule.Decimal != "-1.234" || *row.ReturnAmount != 1 || row.Penalty != nil || *row.RRDate != "2026-12-03" {
			t.Fatalf("bad row: %+v", row)
		}
		other := report.Rows[1]
		if *other.Currency != "KZT" || other.DeliveryService.MinorUnits != 1230 || other.Deduction != nil || other.ForPay != nil {
			t.Fatalf("bad row: %+v", other)
		}
	})
}

func TestMalformedAndEmpty(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
		want       error
	}{
		{"empty204", "", 204, nil}, {"empty200", "[]", 200, ErrMalformed}, {"null", "null", 200, ErrMalformed}, {"missing cursor", `[{"forPay":"1"}]`, 200, ErrMalformed}, {"bad money", `[{"rrdId":1,"forPay":"secret-test-token"}]`, 200, ErrMalformed}, {"bad row", `[null]`, 200, ErrMalformed}, {"overflow", `[{"rrdId":1,"forPay":"92233720368547758.08"}]`, 200, ErrMalformed}, {"raw error", "secret-test-token", 400, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fakeClient(t, DefaultFinanceURL, func(*http.Request) (*http.Response, error) { return response(tc.code, tc.body), nil })
			report, err := c.Finance(t.Context(), from, to)
			if tc.code == 400 {
				if err == nil || strings.Contains(err.Error(), "secret-test-token") {
					t.Fatalf("bad error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) || (tc.code == 204 && !report.NoData) {
				t.Fatalf("report=%+v err=%v", report, err)
			}
		})
	}
	for _, body := range []string{`{}`, `{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB"}}`, `{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":null}}`} {
		c := fakeClient(t, DefaultAnalyticsURL, func(*http.Request) (*http.Response, error) { return response(200, body), nil })
		if _, err := c.Orders(t.Context(), from, to); !errors.Is(err, ErrMalformed) {
			t.Fatalf("missing orders accepted: %v", err)
		}
	}
}

func TestRetryAndRedirect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		started := time.Now()
		c := fakeClient(t, DefaultFinanceURL, func(*http.Request) (*http.Response, error) {
			calls++
			r := response(429, "secret-test-token")
			r.Header.Set("X-Ratelimit-Retry", "75")
			return r, nil
		})
		if _, err := c.Finance(t.Context(), from, to); !errors.Is(err, ErrRateLimited) || calls != 3 || time.Since(started) != 150*time.Second {
			t.Fatalf("retry: calls=%d elapsed=%v err=%v", calls, time.Since(started), err)
		}
	})
	c := fakeClient(t, DefaultFinanceURL, func(*http.Request) (*http.Response, error) {
		r := response(307, "secret-test-token")
		r.Header.Set("Location", "https://evil.example/secret-test-token")
		return r, nil
	})
	if _, err := c.Finance(t.Context(), from, to); !errors.Is(err, ErrRedirect) {
		t.Fatalf("redirect err=%v", err)
	}
	c = fakeClient(t, DefaultFinanceURL, func(*http.Request) (*http.Response, error) { return nil, errors.New("secret-test-token") })
	if _, err := c.Finance(t.Context(), from, to); !errors.Is(err, ErrTransport) {
		t.Fatalf("transport error: %v", err)
	}
}

func TestRepeatedFinanceCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := fakeClient(t, DefaultFinanceURL, func(*http.Request) (*http.Response, error) { return response(200, `[{"rrdId":7}]`), nil })
		report, err := c.Finance(t.Context(), from, to)
		if !errors.Is(err, ErrMalformed) || len(report.Rows) != 0 {
			t.Fatalf("repeated cursor accepted: %+v %v", report, err)
		}
	})
}

func TestSnapshotChanges(t *testing.T) {
	for _, second := range []string{
		`{"data":{"snapshotTime":"2026-12-11T00:00:00Z","currency":"RUB","orders":[]}}`,
		`{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"KZT","orders":[]}}`,
		`{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[{"nmId":1,"srid":"s","createdAt":"2026-12-03T00:00:00Z","updatedAt":"2026-12-04T00:00:00Z","status":"created"}]}}`,
	} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			c := fakeClient(t, DefaultAnalyticsURL, func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return response(200, `{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[{"nmId":1,"srid":"s","createdAt":"2026-12-03T00:00:00Z","updatedAt":"2026-12-04T00:00:00Z","status":"created"}]}}`), nil
				}
				return response(200, second), nil
			})
			report, err := c.Orders(t.Context(), from, to)
			if !errors.Is(err, ErrMalformed) || len(report.Rows) != 0 {
				t.Fatalf("inconsistent snapshot accepted: %+v %v", report, err)
			}
		})
	}
}

func TestAmountPrecision(t *testing.T) {
	for _, tc := range []struct {
		input string
		minor int64
		known bool
	}{
		{`"92233720368547758.07"`, 9223372036854775807, true},
		{`"-92233720368547758.08"`, -9223372036854775808, true},
		{`"1.2300"`, 123, true}, {`1e-2`, 1, true}, {`"-0.001"`, 0, false},
	} {
		var a Amount
		if err := json.Unmarshal([]byte(tc.input), &a); err != nil || a.MinorUnitsKnown != tc.known || a.MinorUnits != tc.minor {
			t.Fatalf("%s: %+v %v", tc.input, a, err)
		}
	}
}

func TestFinanceControls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		started := time.Now()
		c := fakeClient(t, DefaultFinanceControlsURL, func(r *http.Request) (*http.Response, error) {
			var req financeControlRequest
			decodeRequest(t, r, &req)
			if req.DateFrom != "2026-12-02T00:00:00" || req.DateTo != "2026-12-09T00:00:00" || req.Period != "weekly" || req.Limit != 1000 || req.Offset != calls {
				t.Fatalf("bad request: %+v", req)
			}
			if time.Since(started) != time.Duration(calls)*time.Minute {
				t.Fatal("missing rate gate")
			}
			calls++
			switch calls {
			case 1:
				return response(200, `[{"reportId":9007199254740993,"reportType":1,"currency":"RUB","dateFrom":"2026-12-02","dateTo":"2026-12-08","createDate":"2026-12-09","retailAmountSum":"258.000","forPaySum":"183.79","bankPaymentSum":"-1.349","paymentSchedule":"-1","deductionSum":0}]`), nil
			case 2:
				return response(200, `[{"reportId":2,"reportType":2,"currency":"KZT","bankPaymentSum":null}]`), nil
			default:
				return response(204, ""), nil
			}
		})
		report, err := c.FinanceControls(t.Context(), from, to)
		if err != nil || report.NoData || report.Period != "weekly" || len(report.Rows) != 2 || calls != 3 {
			t.Fatalf("report=%+v err=%v calls=%d", report, err, calls)
		}
		row := report.Rows[0]
		if row.ReportID != 9007199254740993 || row.ReportType != 1 || row.Currency != "RUB" || row.DateFrom != "2026-12-02" || row.DateTo != "2026-12-08" || row.CreateDate != "2026-12-09" || row.RetailAmountSum.Decimal != "258.000" || row.ForPaySum.MinorUnits != 18379 || row.BankPaymentSum.Decimal != "-1.349" || row.BankPaymentSum.MinorUnitsKnown || row.PaymentSchedule.MinorUnits != -100 || row.DeductionSum.MinorUnits != 0 || row.PenaltySum != nil || report.Rows[1].BankPaymentSum != nil {
			t.Fatalf("bad control row: %+v", row)
		}
	})
}

func TestFinanceControlsMalformed(t *testing.T) {
	for _, body := range []string{`[]`, `null`, `[null]`, `[{"reportId":1}]`, `[{"reportId":1,"currency":"RUB","bankPaymentSum":"bad"}]`} {
		c := fakeClient(t, DefaultFinanceControlsURL, func(*http.Request) (*http.Response, error) { return response(200, body), nil })
		if _, err := c.FinanceControls(t.Context(), from, to); !errors.Is(err, ErrMalformed) {
			t.Fatalf("body %s accepted: %v", body, err)
		}
	}
	c := fakeClient(t, DefaultFinanceControlsURL, func(*http.Request) (*http.Response, error) { return response(204, ""), nil })
	if report, err := c.FinanceControls(t.Context(), from, to); err != nil || !report.NoData || len(report.Rows) != 0 {
		t.Fatalf("empty: %+v %v", report, err)
	}
	synctest.Test(t, func(t *testing.T) {
		c := fakeClient(t, DefaultFinanceControlsURL, func(*http.Request) (*http.Response, error) {
			return response(200, `[{"reportId":1,"currency":"RUB"}]`), nil
		})
		if report, err := c.FinanceControls(t.Context(), from, to); !errors.Is(err, ErrMalformed) || len(report.Rows) != 0 {
			t.Fatalf("duplicate: %+v %v", report, err)
		}
	})
}

func TestProbeOrders(t *testing.T) {
	for _, tc := range []struct {
		body string
		code int
		want error
	}{
		{`{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[{"nmId":1,"srid":"s","createdAt":"2026-12-03T00:00:00Z","updatedAt":"2026-12-04T00:00:00Z","status":"created"}]}}`, 200, nil},
		{`{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[]}}`, 200, nil},
		{`{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[{}]}}`, 200, ErrMalformed},
		{`{"data":{"snapshotTime":"2026-12-10T00:00:00Z","currency":"RUB","orders":[{},{}]}}`, 200, ErrMalformed},
		{`{}`, 200, ErrMalformed}, {``, 429, ErrRateLimited}, {``, 401, ErrUnauthorized},
	} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			c := fakeClient(t, DefaultAnalyticsURL, func(r *http.Request) (*http.Response, error) {
				calls++
				var req orderRequest
				decodeRequest(t, r, &req)
				if req.Pagination.Limit != 1 || req.Pagination.Offset != 0 || req.Pagination.SnapshotTime != "" || req.SelectedPeriod.Start != from.Format(time.RFC3339) || req.SelectedPeriod.End != to.Format(time.RFC3339) {
					t.Fatalf("bad probe: %+v", req)
				}
				return response(tc.code, tc.body), nil
			})
			if err := c.ProbeOrders(t.Context(), from, to); !errors.Is(err, tc.want) || calls != 1 {
				t.Fatalf("probe calls=%d err=%v want=%v", calls, err, tc.want)
			}
		})
	}
}
