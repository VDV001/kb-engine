package wildberries

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Analytics endpoints and limits for the WB reports.
const (
	DefaultWBStocksURL     = "https://seller-analytics-api.wildberries.ru/api/analytics/v1/stocks-report/wb-warehouses"
	DefaultSellerStocksURL = "https://seller-analytics-api.wildberries.ru/api/analytics/v1/stocks-report/seller-warehouses"
	DefaultFunnelURL       = "https://seller-analytics-api.wildberries.ru/api/analytics/v3/sales-funnel/products"
	stockLimit             = 250000
	funnelLimit            = 1000
)

// ErrSellerToken means the token type cannot access seller warehouse inventory.
var ErrSellerToken = errors.New("wildberries: warehouse reports require a personal token")

// ErrFunnelBaseLimit indicates that the base token cannot finish a multi-page funnel within one request.
var ErrFunnelBaseLimit = errors.New("wildberries: base token cannot complete funnel with 1000 or more products")

// ErrFunnelBaseRate reports a base-token funnel request during its cooldown.
var ErrFunnelBaseRate = errors.New("wildberries: base token funnel cooldown; use a personal token")

// ErrServiceToken indicates an unsupported service or test token.
var ErrServiceToken = errors.New("wildberries: use a personal token for this integration")

// StockRow retains the size and warehouse identity, including negative WB
// aggregate IDs. Transit figures are separate from available quantity.
type StockRow struct {
	NmID            int64  `json:"nmId"`
	ChrtID          uint64 `json:"chrtId"`
	WarehouseID     int64  `json:"warehouseId"`
	WarehouseName   string `json:"warehouseName"`
	RegionName      string `json:"regionName"`
	Quantity        *int64 `json:"quantity"`
	InWayToClient   *int64 `json:"inWayToClient"`
	InWayFromClient *int64 `json:"inWayFromClient"`
}

// StockReport contains a completed inventory read from one distinct source.
// WB does not provide a snapshot cursor; offset pages can span source updates.
type StockReport struct {
	LoadedAt string     `json:"loadedAt"`
	Rows     []StockRow `json:"rows"`
}

type stockRequest struct {
	NmIDs  []int64 `json:"nmIds"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
}

type tokenClaims struct {
	Access int    `json:"acc"`
	SID    string `json:"sid"`
}

func (c *Client) tokenClaims() tokenClaims {
	_, rest, ok := strings.Cut(c.Token, ".")
	payload, _, ok2 := strings.Cut(rest, ".")
	if !ok || !ok2 {
		return tokenClaims{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	var claims tokenClaims
	if err != nil || json.Unmarshal(raw, &claims) != nil {
		return tokenClaims{}
	}
	claims.SID = strings.ToLower(claims.SID)
	return claims
}

// WBStocks reads the WB warehouse report (FBW/FBO).
func (c *Client) WBStocks(ctx context.Context) (StockReport, error) {
	if acc := c.tokenClaims().Access; acc == 1 || acc == 2 || acc == 4 {
		return StockReport{}, ErrSellerToken
	}
	return c.stocks(ctx, DefaultWBStocksURL, &c.stockWBGate, stockLimit)
}

// SellerStocks reads the distinct seller-warehouse report (FBS and other
// seller-fulfilled models). The API authoritatively checks token permissions.
func (c *Client) SellerStocks(ctx context.Context) (StockReport, error) {
	if acc := c.tokenClaims().Access; acc == 1 || acc == 2 || acc == 4 {
		return StockReport{}, ErrSellerToken
	}
	return c.stocks(ctx, DefaultSellerStocksURL, &c.stockSellerGate, stockLimit)
}

func (c *Client) stocks(ctx context.Context, endpoint string, gate *rateGate, limit int) (StockReport, error) {
	gate = c.sharedGate(gate, endpoint)
	req := stockRequest{NmIDs: []int64{}, Limit: limit}
	out := StockReport{Rows: []StockRow{}}
	type key struct {
		nm, warehouse int64
		chrt          uint64
	}
	seen := map[key]struct{}{}
	for range 20 { // ponytail: cap at five million rows; larger reports need filtered batches.
		var res struct {
			Data *struct {
				Items []StockRow `json:"items"`
			} `json:"data"`
		}
		status, err := c.post(ctx, endpoint, gate, 20*time.Second, req, &res, maxAttempts)
		if err != nil {
			return StockReport{}, err
		}
		if status == http.StatusNoContent {
			out.LoadedAt = time.Now().Format(time.RFC3339)
			return out, nil
		}
		if res.Data == nil || res.Data.Items == nil || len(res.Data.Items) > req.Limit {
			return StockReport{}, ErrMalformed
		}
		for _, row := range res.Data.Items {
			k := key{row.NmID, row.WarehouseID, row.ChrtID}
			if _, duplicate := seen[k]; duplicate || !validStockRow(row) {
				return StockReport{}, ErrMalformed
			}
			seen[k] = struct{}{}
			out.Rows = append(out.Rows, row)
		}
		if len(res.Data.Items) < req.Limit {
			out.LoadedAt = time.Now().Format(time.RFC3339)
			return out, nil
		}
		req.Offset += len(res.Data.Items)
	}
	return StockReport{}, ErrTooManyPages
}

func validStockRow(row StockRow) bool {
	return row.NmID > 0 && row.ChrtID != 0 && row.WarehouseID != 0 && row.Quantity != nil && *row.Quantity >= 0 &&
		(row.InWayToClient == nil || *row.InWayToClient >= 0) && (row.InWayFromClient == nil || *row.InWayFromClient >= 0)
}

type datePeriod struct {
	Start string `json:"start"`
	End   string `json:"end"`
}
type funnelRequest struct {
	SelectedPeriod datePeriod `json:"selectedPeriod"`
	Limit          int        `json:"limit"`
	Offset         int        `json:"offset"`
}

// FunnelProduct identifies a listing in the selected order cohort.
type FunnelProduct struct {
	NmID       int64  `json:"nmId"`
	VendorCode string `json:"vendorCode"`
	Title      string `json:"title"`
}

// FunnelRow contains counts for the selected order-date cohort.
type FunnelRow struct {
	Product   FunnelProduct `json:"product"`
	Statistic struct {
		Selected struct {
			Period      datePeriod `json:"period"`
			OrderCount  *int64     `json:"orderCount"`
			BuyoutCount *int64     `json:"buyoutCount"`
		} `json:"selected"`
	} `json:"statistic"`
}

// Funnel reads the order-date cohort statistics, including observed buyouts.
// WB does not expose a snapshot cursor; duplicate listings invalidate the read.
func (c *Client) Funnel(ctx context.Context, from, to time.Time) ([]FunnelRow, error) {
	if !validFunnelPeriod(from, to) {
		return nil, ErrPeriod
	}
	req := funnelRequest{SelectedPeriod: datePeriod{from.Format(time.DateOnly), to.Format(time.DateOnly)}, Limit: funnelLimit}
	acc := c.tokenClaims().Access
	if acc == 2 || acc == 4 {
		return nil, ErrServiceToken
	}
	interval := 20 * time.Second
	if acc == 1 {
		interval = 30 * time.Minute
	}
	gate := c.sharedGate(&c.funnelGate, DefaultFunnelURL)
	out := []FunnelRow{}
	seen := map[int64]struct{}{}
	for range maxPages {
		rows, err := c.funnelPage(ctx, gate, interval, req)
		if err != nil {
			return nil, err
		}
		if !uniqueFunnelRows(seen, rows) {
			return nil, ErrMalformed
		}
		out = append(out, rows...)
		if len(rows) < req.Limit {
			return out, nil
		}
		if acc == 1 {
			return nil, ErrFunnelBaseLimit
		}
		req.Offset += len(rows)
	}
	return nil, ErrTooManyPages
}

func validFunnelPeriod(from, to time.Time) bool {
	return !from.IsZero() && !to.IsZero() && !to.Before(from) && to.Sub(from) < 365*24*time.Hour
}

func (c *Client) funnelPage(ctx context.Context, gate *rateGate, interval time.Duration, req funnelRequest) ([]FunnelRow, error) {
	var raw jsontext.Value
	status, err := c.post(ctx, DefaultFunnelURL, gate, interval, req, &raw, maxAttempts)
	if interval >= 30*time.Minute && errors.Is(err, ErrRateLimited) {
		return nil, errors.Join(ErrFunnelBaseRate, err)
	}
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, ErrMalformed
	}
	return decodeFunnelPage(raw, req)
}

func uniqueFunnelRows(seen map[int64]struct{}, rows []FunnelRow) bool {
	for _, row := range rows {
		if _, duplicate := seen[row.Product.NmID]; duplicate {
			return false
		}
		seen[row.Product.NmID] = struct{}{}
	}
	return true
}

func decodeFunnelPage(raw jsontext.Value, req funnelRequest) ([]FunnelRow, error) {
	// The method also documents an empty array when no listings match.
	if bytes.Equal(bytes.TrimSpace(raw), []byte("[]")) {
		return []FunnelRow{}, nil
	}
	var res struct {
		Data *struct {
			Products []FunnelRow `json:"products"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Data == nil || res.Data.Products == nil || len(res.Data.Products) > req.Limit {
		return nil, ErrMalformed
	}
	for _, row := range res.Data.Products {
		if !validFunnelRow(row, req.SelectedPeriod) {
			return nil, ErrMalformed
		}
	}
	return res.Data.Products, nil
}

func validFunnelRow(row FunnelRow, period datePeriod) bool {
	v := row.Statistic.Selected
	return row.Product.NmID > 0 && v.Period == period && (v.OrderCount == nil || *v.OrderCount >= 0) && (v.BuyoutCount == nil || *v.BuyoutCount >= 0)
}
