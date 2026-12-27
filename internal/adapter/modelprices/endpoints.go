package modelprices

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"

	"github.com/daniil/kb-engine/internal/domain"
)

// ProviderEndpoint reports dollars per million tokens. Empty rates are unknown.
type ProviderEndpoint struct {
	Provider     string `json:"provider"`
	In           string `json:"in"`
	Out          string `json:"out"`
	CacheRead    string `json:"cacheRead"`
	CacheWrite   string `json:"cacheWrite"`
	Availability string `json:"availability"`
}

var endpointModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*/[a-zA-Z0-9][a-zA-Z0-9._:-]*$`)
var endpointProvider = regexp.MustCompile(`^[a-z0-9]+([-_][a-z0-9]+)*$`)

// ProviderEndpoints fetches current provider rates independently of the daily model snapshot.
func (c *Cache) ProviderEndpoints(ctx context.Context, model string) ([]ProviderEndpoint, error) {
	if c.BaseURL != vercelCatalogURL || !endpointModel.MatchString(model) {
		return nil, errors.New("неподдерживаемый шлюз или ID модели")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, vercelCatalogURL+"/models/"+model+"/endpoints", nil)
	if err != nil {
		return nil, err
	}
	// Keep the caller's transport and timeout, but omit cookies and refuse redirects.
	client := http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if c.HTTP != nil {
		client.Transport = c.HTTP.Transport
		client.Timeout = c.HTTP.Timeout
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("каталог поставщиков: HTTP %d", resp.StatusCode)
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, errors.New("слишком большой ответ каталога поставщиков")
	}
	return decodeProviderEndpoints(model, body)
}

func decodeProviderEndpoints(model string, body []byte) ([]ProviderEndpoint, error) {
	var response struct {
		Data struct {
			ID        string `json:"id"`
			Endpoints []struct {
				Provider string         `json:"provider_name"`
				Status   jsontext.Value `json:"status"`
				Pricing  jsontext.Value `json:"pricing"`
			} `json:"endpoints"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("каталог поставщиков: %w", err)
	}
	if response.Data.ID != model || response.Data.Endpoints == nil {
		return nil, errors.New("каталог поставщиков не соответствует модели")
	}
	var rows []ProviderEndpoint
	indices := make(map[string]int)
	for _, e := range response.Data.Endpoints {
		if len(e.Provider) >= 80 || !endpointProvider.MatchString(e.Provider) {
			continue
		}
		var rates price
		_ = json.Unmarshal(e.Pricing, &rates)
		row := ProviderEndpoint{
			Provider:     e.Provider,
			In:           endpointRate(rates["prompt"]),
			Out:          endpointRate(rates["completion"]),
			CacheRead:    endpointRate(rates["input_cache_read"]),
			CacheWrite:   endpointRate(rates["input_cache_write"]),
			Availability: providerAvailability(e.Status),
		}
		if i, ok := indices[row.Provider]; ok {
			rows[i].merge(row)
		} else {
			indices[row.Provider] = len(rows)
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func providerAvailability(raw jsontext.Value) string {
	var status int
	if raw.Kind() != '0' || json.Unmarshal(raw, &status) != nil {
		return "unknown"
	}
	if status == 0 {
		return "available"
	}
	return "unavailable"
}

func endpointRate(raw jsontext.Value) string {
	var value string
	if raw.Kind() == '0' {
		value = string(raw)
	} else if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	rate, err := domain.ParseModelPricePerToken(value, "0")
	if err != nil {
		return ""
	}
	in, _ := rate.PerMillion()
	return in
}

// One live endpoint suffices for routing. Only rates shared by every endpoint
// can be quoted for the provider, even when some endpoints are currently down.
func (p *ProviderEndpoint) merge(other ProviderEndpoint) {
	if other.Availability == "available" || p.Availability == "unavailable" {
		p.Availability = other.Availability
	}
	if p.In != other.In {
		p.In = ""
	}
	if p.Out != other.Out {
		p.Out = ""
	}
	if p.CacheRead != other.CacheRead {
		p.CacheRead = ""
	}
	if p.CacheWrite != other.CacheWrite {
		p.CacheWrite = ""
	}
}
