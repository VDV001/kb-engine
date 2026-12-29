package wildberries

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/loopback"
)

// Default endpoint URLs and request limits for the Wildberries API.
const (
	DefaultAnalyticsURL       = "https://seller-analytics-api.wildberries.ru/api/analytics/v1/order-feed"
	DefaultFinanceControlsURL = "https://finance-api.wildberries.ru/api/finance/v1/sales-reports/list"
	DefaultFinanceURL         = "https://finance-api.wildberries.ru/api/finance/v1/sales-reports/detailed"
	orderLimit                = 10000
	financeLimit              = 10000
	financeControlsLimit      = 1000
	maxPages                  = 500 // ponytail: 5 million rows per report; split larger imports by period.
	maxResponse               = 64 << 20
	maxAttempts               = 3
	requestInterval           = time.Minute
)

// Client reads one seller profile. URL overrides are complete endpoint URLs.
// Rate limits are shared across clients by seller and API method.
// Client must not be copied after first use or mutated during requests.
// Personal tokens are supported; service authentication is not implemented.
type Client struct {
	Token               string
	HTTP                *http.Client
	AnalyticsURL        string
	FinanceURL          string
	FinanceControlsURL  string
	analyticsGate       rateGate
	financeGate         rateGate
	financeControlsGate rateGate
	stockWBGate         rateGate
	stockSellerGate     rateGate
	funnelGate          rateGate
}

type rateGate struct {
	mu      sync.Mutex
	retryAt time.Time
	last    time.Time
}

// The index and its random key share the process lifetime. Token rotation
// keeps the same gate without storing a seller ID or a reusable public digest.
var sellerGateKey = func() (key [sha256.Size]byte) {
	_, _ = rand.Read(key[:])
	return key
}()

func sellerTag(sid string) [sha256.Size]byte {
	mac := hmac.New(sha256.New, sellerGateKey[:])
	_, _ = mac.Write([]byte(sid))
	return [sha256.Size]byte(mac.Sum(nil))
}

type sellerMethod struct {
	seller [sha256.Size]byte
	method string
}

// ponytail: keep gates for the desktop process lifetime; expire inactive seller
// keys if this adapter is used in a long-lived multi-tenant server.
var sellerGates sync.Map // sellerMethod -> *rateGate

func (c *Client) sharedGate(local *rateGate, method string) *rateGate {
	sid := c.tokenClaims().SID
	if sid == "" {
		// Invalid/legacy opaque credentials have no seller identity.
		return local
	}
	key := sellerMethod{sellerTag(sid), method}
	gate, _ := sellerGates.LoadOrStore(key, &rateGate{})
	return gate.(*rateGate)
}

func (g *rateGate) wait(ctx context.Context, interval time.Duration) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		g.mu.Lock()
		delay := time.Until(maxTime(g.retryAt, g.last.Add(interval)))
		if delay <= 0 {
			g.last = time.Now()
			g.mu.Unlock()
			return nil
		}
		g.mu.Unlock()
		if interval >= 30*time.Minute || delay > 5*time.Minute {
			return ErrRateLimited
		}
		if deadline, ok := ctx.Deadline(); ok && time.Now().Add(delay).After(deadline) {
			return ErrRateLimited
		}
		if err := sleep(ctx, delay); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type orderRequest struct {
	SelectedPeriod struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"selectedPeriod"`
	Pagination struct {
		SnapshotTime string `json:"snapshotTime,omitempty"`
		Offset       int    `json:"offset"`
		Limit        int    `json:"limit"`
	} `json:"pagination"`
}

type orderResponse struct {
	Data *struct {
		SnapshotTime string     `json:"snapshotTime"`
		Currency     string     `json:"currency"`
		Orders       []OrderRow `json:"orders"`
	} `json:"data"`
}

func newOrderRequest(from, to time.Time, limit int) (orderRequest, error) {
	var req orderRequest
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return req, ErrPeriod
	}
	req.SelectedPeriod.Start = from.Format(time.RFC3339Nano)
	req.SelectedPeriod.End = to.Format(time.RFC3339Nano)
	req.Pagination.Limit = limit
	return req, nil
}

func (c *Client) orderPage(ctx context.Context, req orderRequest, attempts int) (OrderReport, error) {
	var res orderResponse
	status, err := c.post(ctx, cmp.Or(c.AnalyticsURL, DefaultAnalyticsURL), c.sharedGate(&c.analyticsGate, DefaultAnalyticsURL), requestInterval, req, &res, attempts)
	if err != nil {
		return OrderReport{}, err
	}
	if status != http.StatusOK || res.Data == nil || res.Data.Orders == nil || res.Data.Currency == "" {
		return OrderReport{}, ErrMalformed
	}
	data := res.Data
	if _, err := time.Parse(time.RFC3339Nano, data.SnapshotTime); err != nil || len(data.Orders) > req.Pagination.Limit {
		return OrderReport{}, ErrMalformed
	}
	for _, row := range data.Orders {
		if !validOrderRow(row) {
			return OrderReport{}, ErrMalformed
		}
	}
	return OrderReport{SnapshotTime: data.SnapshotTime, Currency: data.Currency, Rows: data.Orders}, nil
}

func validOrderRow(row OrderRow) bool {
	return row.NmID > 0 && row.SRID != "" && row.Status != "" && !row.CreatedAt.IsZero() && !row.UpdatedAt.IsZero()
}

// ProbeOrders validates one order-feed response with limit 1.
func (c *Client) ProbeOrders(ctx context.Context, from, to time.Time) error {
	req, err := newOrderRequest(from, to, 1)
	if err != nil {
		return err
	}
	_, err = c.orderPage(ctx, req, 1)
	return err
}

// Orders retrieves orders by current status date, over the supplied time range.
// WB supports the last 31 days. The report is returned only after an empty page.
func (c *Client) Orders(ctx context.Context, from, to time.Time) (OrderReport, error) {
	req, err := newOrderRequest(from, to, orderLimit)
	if err != nil {
		return OrderReport{}, err
	}
	// A complete snapshot requires reading pages to the empty terminator.
	// One request per three hours does not fit the Desktop report window.
	if c.tokenClaims().Access == 1 {
		return OrderReport{}, ErrOrderFeedBase
	}
	out := OrderReport{Rows: []OrderRow{}}
	seen := make(map[string]struct{})
	for range maxPages {
		page, err := c.orderPage(ctx, req, maxAttempts)
		if err != nil {
			return OrderReport{}, err
		}
		if out.SnapshotTime == "" {
			out.SnapshotTime, out.Currency = page.SnapshotTime, page.Currency
		}
		if page.SnapshotTime != out.SnapshotTime || page.Currency != out.Currency {
			return OrderReport{}, ErrMalformed
		}
		if len(page.Rows) == 0 {
			return out, nil
		}
		for _, row := range page.Rows {
			if _, exists := seen[row.SRID]; exists {
				return OrderReport{}, ErrMalformed
			}
			seen[row.SRID] = struct{}{}
		}
		out.Rows = append(out.Rows, page.Rows...)
		req.Pagination.SnapshotTime = out.SnapshotTime
		req.Pagination.Offset += len(page.Rows)
	}
	return OrderReport{}, ErrTooManyPages
}

type financeRequest struct {
	DateFrom string `json:"dateFrom"`
	DateTo   string `json:"dateTo"`
	Limit    int    `json:"limit"`
	RRDID    int64  `json:"rrdId"`
	Period   string `json:"period"`
}

// Finance retrieves weekly report details (WB's default periodicity) by Moscow
// time, preserving all rows until the documented HTTP 204 terminator.
func (c *Client) Finance(ctx context.Context, from, to time.Time) (FinanceReport, error) {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return FinanceReport{}, ErrPeriod
	}
	req := financeRequest{
		DateFrom: financeDate(from),
		DateTo:   financeDate(to),
		Limit:    financeLimit, Period: "weekly",
	}
	out := FinanceReport{Period: req.Period, Rows: []FinanceRow{}}
	for range maxPages {
		var rows []FinanceRow
		status, err := c.post(ctx, cmp.Or(c.FinanceURL, DefaultFinanceURL), c.sharedGate(&c.financeGate, DefaultFinanceURL), requestInterval, req, &rows, maxAttempts)
		if err != nil {
			return FinanceReport{}, err
		}
		if status == http.StatusNoContent {
			out.NoData = len(out.Rows) == 0
			return out, nil
		}
		if len(rows) == 0 || len(rows) > financeLimit {
			return FinanceReport{}, ErrMalformed
		}
		for _, row := range rows {
			if row.RRDID <= req.RRDID {
				return FinanceReport{}, ErrMalformed
			}
			req.RRDID = row.RRDID
		}
		out.Rows = append(out.Rows, rows...)
	}
	return FinanceReport{}, ErrTooManyPages
}

func financeDate(t time.Time) string {
	return t.In(time.FixedZone("MSK", 3*60*60)).Format("2006-01-02T15:04:05.999999999")
}

type financeControlRequest struct {
	DateFrom string `json:"dateFrom"`
	DateTo   string `json:"dateTo"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
	Period   string `json:"period"`
}

// FinanceControls retrieves independent weekly report totals, using the same
// reporting frequency and Moscow time as Finance. A short page is not terminal.
func (c *Client) FinanceControls(ctx context.Context, from, to time.Time) (FinanceControlReport, error) {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return FinanceControlReport{}, ErrPeriod
	}
	req := financeControlRequest{
		DateFrom: financeDate(from), DateTo: financeDate(to),
		Limit: financeControlsLimit, Period: "weekly",
	}
	out := FinanceControlReport{Period: req.Period, Rows: []FinanceControlRow{}}
	seen := make(map[reportKey]struct{})
	for range maxPages {
		var rows []FinanceControlRow
		status, err := c.post(ctx, cmp.Or(c.FinanceControlsURL, DefaultFinanceControlsURL), c.sharedGate(&c.financeControlsGate, DefaultFinanceControlsURL), requestInterval, req, &rows, maxAttempts)
		if err != nil {
			return FinanceControlReport{}, err
		}
		if status == http.StatusNoContent {
			out.NoData = len(out.Rows) == 0
			return out, nil
		}
		if len(rows) == 0 || len(rows) > req.Limit {
			return FinanceControlReport{}, ErrMalformed
		}
		if err := validateFinanceControlRows(rows, seen); err != nil {
			return FinanceControlReport{}, err
		}
		out.Rows = append(out.Rows, rows...)
		req.Offset += len(rows)
	}
	return FinanceControlReport{}, ErrTooManyPages
}

type reportKey struct {
	id       int64
	currency string
}

func validateFinanceControlRows(rows []FinanceControlRow, seen map[reportKey]struct{}) error {
	for _, row := range rows {
		if row.ReportID <= 0 || row.Currency == "" {
			return ErrMalformed
		}
		key := reportKey{row.ReportID, row.Currency}
		if _, exists := seen[key]; exists {
			return ErrMalformed
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && loopback.Host(u.Hostname()))
}

func (c *Client) post(ctx context.Context, endpoint string, gate *rateGate, interval time.Duration, body, result any, attempts int) (int, error) {
	if !validEndpoint(endpoint) {
		return 0, ErrEndpoint
	}
	if c.Token == "" {
		return 0, ErrUnauthorized
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, ErrPeriod
	}
	client := c.requestHTTP()
	for attempt := range attempts {
		if err := gate.wait(ctx, interval); err != nil {
			return 0, err
		}
		res, err := c.sendPost(ctx, client, endpoint, payload)
		if err != nil {
			return 0, err
		}
		status, err := readResponse(res, result)
		if err != nil || !retryableStatus(status) {
			return status, err
		}
		gate.observeRetry(status, res.Header)
		if attempt == attempts-1 || interval >= 30*time.Minute {
			return 0, retryError(status)
		}
		if err := waitRetry(ctx, res.Header); err != nil {
			return 0, err
		}
	}
	return 0, ErrRateLimited
}

func (c *Client) requestHTTP() *http.Client {
	client := http.Client{Timeout: time.Minute}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func (g *rateGate) observeRetry(status int, header http.Header) {
	if status != http.StatusTooManyRequests {
		return
	}
	// Apply retry cooldown to all connections, including the final attempt.
	g.mu.Lock()
	defer g.mu.Unlock()
	g.retryAt = maxTime(g.retryAt, time.Now().Add(retryDelay(header)))
}

func (c *Client) sendPost(ctx context.Context, client *http.Client, endpoint string, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, ErrEndpoint
	}
	req.Header.Set("Authorization", c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrTransport
	}
	return res, nil
}

func readResponse(res *http.Response, result any) (int, error) {
	status := res.StatusCode
	if status == http.StatusOK {
		data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
		// Body close is cleanup; the read and decode determine the response result.
		_ = res.Body.Close()
		if err != nil || len(data) > maxResponse || json.Unmarshal(data, result) != nil {
			return 0, ErrMalformed
		}
		return status, nil
	}
	// Close unread error bodies without overriding the HTTP status.
	_ = res.Body.Close()
	switch {
	case status == http.StatusNoContent || retryableStatus(status):
		return status, nil
	case status >= 300 && status < 400:
		return 0, ErrRedirect
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return 0, ErrUnauthorized
	default:
		return 0, fmt.Errorf("wildberries: HTTP %d", status)
	}
}

func retryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500 && status <= 599
}

func retryError(status int) error {
	if status == http.StatusTooManyRequests {
		return ErrRateLimited
	}
	return fmt.Errorf("wildberries: HTTP %d", status)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func waitRetry(ctx context.Context, header http.Header) error {
	delay := retryDelay(header)
	if delay > 5*time.Minute {
		return ErrRateLimited
	}
	if delay > 0 {
		return sleep(ctx, delay)
	}
	return nil
}

func retryDelay(h http.Header) time.Duration {
	var delay time.Duration
	for _, name := range []string{"Retry-After", "X-Ratelimit-Retry"} {
		raw := h.Get(name)
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			n = min(n, 86400)
			delay = max(delay, time.Duration(n)*time.Second)
		} else if when, err := http.ParseTime(raw); err == nil {
			delay = max(delay, time.Until(when))
		}
	}
	return delay
}
