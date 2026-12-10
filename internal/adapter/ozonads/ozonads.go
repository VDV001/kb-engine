// Package ozonads reads CPC advertising reports from Ozon Performance API.
package ozonads

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// DefaultURL is the only host to which this client sends credentials.
const DefaultURL = "https://api-performance.ozon.ru"

var (
	// ErrUnauthorized indicates that the access key or token was rejected.
	ErrUnauthorized = errors.New("сервер Ozon Performance API не принял ключ")
	// ErrForbidden indicates that the caller lacks permission to read.
	ErrForbidden = errors.New("у ключа нет прав на чтение Ozon Performance API")
	// ErrInvalidPeriod indicates that the requested range cannot be reported.
	ErrInvalidPeriod = errors.New("выберите период от 1 до 62 дней")
	// ErrRedirect indicates that Ozon tried to send the request elsewhere.
	ErrRedirect = errors.New("сервер Ozon Performance API ответил перенаправлением")
)

const (
	jsonLimit   = 4 << 20
	reportLimit = 16 << 20
)

// Client reads one Performance API account.
type Client struct {
	BaseURL, ClientID, Secret string
	HTTP                      *http.Client
}

// Campaign is a product campaign with cost per click.
type Campaign struct {
	ID, Title, State, Model string
}

// Row contains statistics for a SKU over the requested campaign period.
type Row struct {
	SKU                                 string
	Impressions, Clicks, Orders         uint64
	OrdersUnavailable, SalesUnavailable bool
	Carts, SoldUnits                    *uint64
	ModelOrders, ModelSoldUnits         *uint64
	Spend, Sales                        domain.Money
	ModelSales, OverallSales            *domain.Money
	ReportedDRR, OverallDRR             *float64
}

// HasModelAttribution reports whether the report identifies sales or orders
// attributed to product models in addition to its direct columns.
func (r Row) HasModelAttribution() bool {
	return (r.ModelSales != nil && !r.ModelSales.IsZero()) ||
		(r.ModelSoldUnits != nil && *r.ModelSoldUnits > 0) ||
		(r.ModelOrders != nil && *r.ModelOrders > 0)
}

type session struct {
	base, bearer string
	http         http.Client
}

func (c Client) authorize(ctx context.Context) (session, error) {
	base := strings.TrimSuffix(cmp.Or(c.BaseURL, DefaultURL), "/")
	if base != DefaultURL {
		return session{}, errors.New("ключ Ozon Performance API передаётся только на api-performance.ozon.ru по HTTPS")
	}
	if strings.TrimSpace(c.ClientID) == "" || strings.TrimSpace(c.Secret) == "" {
		return session{}, ErrUnauthorized
	}
	s := session{base: base}
	if c.HTTP != nil {
		s.http = *c.HTTP
	}
	s.http.Jar = nil
	s.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if s.http.Timeout <= 0 {
		s.http.Timeout = 20 * time.Second
	}
	in := struct {
		ID    string `json:"client_id"`
		Key   string `json:"client_secret"`
		Grant string `json:"grant_type"`
	}{c.ClientID, c.Secret, "client_credentials"}
	var token struct {
		Value string `json:"access_token"`
	}
	if err := s.readJSON(ctx, http.MethodPost, "/api/client/token", in, &token); err != nil {
		return session{}, err
	}
	if token.Value == "" {
		return session{}, errors.New("сервер Ozon Performance API не вернул токен")
	}
	s.bearer = token.Value
	return s, nil
}

type campaignRecord struct {
	ID          json.Number `json:"id"`
	Title       string      `json:"title"`
	State       string      `json:"state"`
	Object      string      `json:"advObjectType"`
	PaymentType string      `json:"paymentType"`
}

const (
	campaignPageSize = 100
	maxCampaignPages = 50
)

// Campaigns reads the account's product campaigns with payment per click.
func (c Client) Campaigns(ctx context.Context) ([]Campaign, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	s, err := c.authorize(ctx)
	if err != nil {
		return nil, err
	}
	out := []Campaign{}
	seen := make(map[string]bool)
	// ponytail: at most 5,000 campaigns per account. For larger catalogues
	// use the provider's filters to narrow the list before paging.
	for page := range maxCampaignPages {
		records, err := s.campaignPage(ctx, page+1)
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			id := record.ID.String()
			if record.Object != "SKU" || record.PaymentType != "CPC" || seen[id] {
				continue
			}
			if !validID(id) {
				return nil, errors.New("сервер Ozon Performance API вернул неверный идентификатор кампании")
			}
			seen[id] = true
			out = append(out, Campaign{ID: id, Title: record.Title, State: record.State, Model: "CPC"})
		}
		if len(records) < campaignPageSize {
			return out, nil
		}
	}
	// A full last page can be the end of a catalogue with exactly 5,000 campaigns.
	overflow, err := s.campaignPage(ctx, maxCampaignPages+1)
	if err != nil {
		return nil, err
	}
	if len(overflow) == 0 {
		return out, nil
	}
	return nil, errors.New("сервер Ozon Performance API вернул слишком много страниц кампаний")
}

func (s session) campaignPage(ctx context.Context, page int) ([]campaignRecord, error) {
	query := url.Values{
		"advObjectType": {"SKU"},
		"page":          {strconv.Itoa(page)},
		"pageSize":      {strconv.Itoa(campaignPageSize)},
	}
	var data struct {
		List json.RawMessage `json:"list"`
	}
	if err := s.readJSON(ctx, http.MethodGet, "/api/client/campaign?"+query.Encode(), nil, &data); err != nil {
		return nil, err
	}
	if len(data.List) == 0 {
		return nil, nil
	}
	// The published sample uses a single object where the schema says array.
	if data.List[0] == '{' {
		var record campaignRecord
		if err := json.Unmarshal(data.List, &record); err != nil {
			return nil, errors.New("сервер Ozon Performance API вернул некорректную кампанию")
		}
		return []campaignRecord{record}, nil
	}
	var records []campaignRecord
	if err := json.Unmarshal(data.List, &records); err != nil {
		return nil, errors.New("сервер Ozon Performance API вернул некорректный список кампаний")
	}
	return records, nil
}

// Report downloads SKU statistics for an inclusive date range in one campaign.
func (c Client) Report(ctx context.Context, campaignID, from, to string) ([]Row, error) {

	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	if startErr != nil || endErr != nil || end.Before(start) || end.After(start.AddDate(0, 0, 61)) {
		return nil, ErrInvalidPeriod
	}
	if !validID(campaignID) {
		return nil, errors.New("неверный идентификатор кампании Ozon")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	s, err := c.authorize(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.submitReport(ctx, campaignID, from, to)
	if err != nil {
		return nil, err
	}
	if err := s.waitForReport(ctx, id); err != nil {
		return nil, err
	}
	query := url.Values{"UUID": {id}}
	data, err := s.read(ctx, http.MethodGet, "/api/client/statistics/report?"+query.Encode(), "text/csv", nil, reportLimit)
	if err != nil {
		return nil, err
	}
	return parseCSV(data)
}

var reportID = regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`)

func (s session) submitReport(ctx context.Context, campaignID, from, to string) (string, error) {
	in := struct {
		Campaigns []string `json:"campaigns"`
		From      string   `json:"dateFrom"`
		To        string   `json:"dateTo"`
		Group     string   `json:"groupBy"`
	}{[]string{campaignID}, from, to, "NO_GROUP_BY"}
	var job struct {
		ID string `json:"UUID"`
	}
	if err := s.readJSON(ctx, http.MethodPost, "/api/client/statistics", in, &job); err != nil {
		return "", err
	}
	if !reportID.MatchString(job.ID) {
		return "", errors.New("сервер Ozon Performance API вернул неверный номер отчёта")
	}
	return job.ID, nil
}

func (s session) waitForReport(ctx context.Context, id string) error {
	for {
		var status struct {
			State string `json:"state"`
		}
		if err := s.readJSON(ctx, http.MethodGet, "/api/client/statistics/"+id, nil, &status); err != nil {
			return err
		}
		switch status.State {
		case "OK":
			return nil
		case "ERROR":
			return errors.New("сервер Ozon не смог сформировать рекламный отчёт")
		case "NOT_STARTED", "IN_PROGRESS":
			timer := time.NewTimer(time.Second)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		default:
			return errors.New("сервер Ozon Performance API вернул неизвестный статус отчёта")
		}
	}
}

func validID(raw string) bool {
	id, err := strconv.ParseUint(raw, 10, 64)
	return err == nil && id != 0
}

func (s session) readJSON(ctx context.Context, method, path string, payload, target any) error {
	data, err := s.read(ctx, method, path, "application/json", payload, jsonLimit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return errors.New("сервер Ozon Performance API вернул некорректный JSON")
	}
	return nil
}

func (s session) read(ctx context.Context, method, path, accept string, payload any, limit int64) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+s.bearer)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("не удалось связаться с Ozon Performance API")
	}

	defer func() { _ = resp.Body.Close() }()
	if err := statusError(resp.StatusCode); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New("не удалось прочитать ответ Ozon Performance API")
	}
	if int64(len(data)) > limit {
		return nil, errors.New("ответ Ozon Performance API слишком велик")
	}
	return data, nil
}

func statusError(code int) error {
	switch {
	case code == http.StatusUnauthorized:
		return ErrUnauthorized
	case code == http.StatusForbidden:
		return ErrForbidden
	case code >= 300 && code < 400:
		return ErrRedirect
	case code == http.StatusTooManyRequests:
		return errors.New("лимит запросов Ozon Performance API исчерпан")
	case code < 200 || code >= 300:
		return fmt.Errorf("сервер Ozon Performance API ответил кодом %d", code)
	default:
		return nil
	}
}
