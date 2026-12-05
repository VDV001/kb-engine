// Package yandexmarket reads seller data from the Yandex Market Partner API.
package yandexmarket

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const origin = "https://api.partner.market.yandex.ru"
const maxPages = 200

// Client reads data from the Yandex Market Partner API.
type Client struct {
	key  string
	http *http.Client
}

// New creates a read-only client for an API key.
func New(key string) Client {
	return Client{key: key, http: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type campaign struct {
	ID       int64  `json:"id"`
	Domain   string `json:"domain"`
	Business struct {
		ID int64 `json:"id"`
	} `json:"business"`
}

type page struct {
	Next string `json:"nextPageToken"`
}

// Item is a seller SKU and quantity on an order.
type Item struct {
	SKU   string `json:"sku"`
	Count int    `json:"count"`
}

// Order is the part of a seller order used by DVK.
type Order struct {
	ID      int64     `json:"id"`
	Status  string    `json:"status"`
	Created time.Time `json:"created,omitzero"`
	Items   []Item    `json:"items"`
}

// Stock is saleable stock for one SKU at one warehouse.
type Stock struct {
	WarehouseID int64  `json:"warehouseId"`
	SKU         string `json:"sku"`
	Available   *int   `json:"available"`
}

// ShopView contains orders for the selected period and current stock.
type ShopView struct {
	Orders []Order `json:"orders"`
	Stocks []Stock `json:"stocks"`
}

func (c Client) request(ctx context.Context, method, path, limit, token string, payload, result any) error {
	query := url.Values{"limit": {limit}}
	if token != "" {
		query.Set("pageToken", token)
	}
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+path+"?"+query.Encode(), body)
	if err != nil {
		return err
	}
	req.Header.Set("Api-Key", c.key)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("запрос к Яндекс Маркету не выполнен: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("доступ к Яндекс Маркету отклонен (HTTP %d); проверьте ключ и права на чтение", resp.StatusCode)
	case http.StatusTooManyRequests:
		return errors.New("достигнут лимит запросов к Яндекс Маркету; повторите позже")
	default:
		return fmt.Errorf("ответ Яндекс Маркета: HTTP %d", resp.StatusCode)
	}
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 16<<20), result); err != nil {
		return errors.New("ответ Яндекс Маркета имеет неожиданный формат")
	}
	return nil
}

// fetchPages stops on a repeated cursor or an unexpectedly large response.
func fetchPages(fetch func(token string) (string, error)) error {
	seen := map[string]bool{}
	token := ""
	for range maxPages {
		next, err := fetch(token)
		if err != nil || next == "" {
			return err
		}
		if seen[next] {
			return errors.New("ответ Яндекс Маркета содержит повторную страницу")
		}
		seen[next], token = true, next
	}
	// ponytail: bounded synchronous loading. For larger shops use an explicit
	// incremental import and publish progress without presenting partial totals.
	return errors.New("получено больше 200 страниц от Яндекс Маркета; для заказов сократите период")
}

// Campaign finds the requested marketplace store accessible to the key.
func (c Client) Campaign(ctx context.Context, id int64) (campaign, error) {
	var result campaign
	err := fetchPages(func(token string) (string, error) {
		var response struct {
			Campaigns []campaign `json:"campaigns"`
			Paging    page       `json:"paging"`
		}
		if err := c.request(ctx, http.MethodGet, "/v2/campaigns", "100", token, nil, &response); err != nil {
			return "", err
		}
		for _, item := range response.Campaigns {
			if item.ID == id && item.Business.ID > 0 {
				result = item
				return "", nil
			}
		}
		return response.Paging.Next, nil
	})
	if err != nil {
		return campaign{}, err
	}
	if result.ID == 0 {
		return campaign{}, errors.New("магазин с таким ID недоступен для этого ключа")
	}
	return result, nil
}

// Shop reads orders and stock for the requested store.
func (c Client) Shop(ctx context.Context, id int64, from, to string) (ShopView, error) {
	campaign, err := c.Campaign(ctx, id)
	if err != nil {
		return ShopView{}, err
	}
	orders, err := c.orders(ctx, campaign, from, to)
	if err != nil {
		return ShopView{}, err
	}
	stocks, err := c.stocks(ctx, id)
	if err != nil {
		return ShopView{}, err
	}
	return ShopView{Orders: orders, Stocks: stocks}, nil
}

func (c Client) orders(ctx context.Context, shop campaign, from, to string) ([]Order, error) {
	out := []Order{}
	payload := map[string]any{
		"campaignIds": []int64{shop.ID},
		"dates":       map[string]string{"creationDateFrom": from, "creationDateTo": to},
	}
	err := fetchPages(func(token string) (string, error) {
		var response struct {
			Paging page `json:"paging"`
			Orders []struct {
				ID      int64     `json:"orderId"`
				Status  string    `json:"status"`
				Created time.Time `json:"creationDate"`
				Fake    bool      `json:"fake"`
				Items   []struct {
					SKU   string `json:"offerId"`
					Count int    `json:"count"`
				} `json:"items"`
			} `json:"orders"`
		}
		path := fmt.Sprintf("/v1/businesses/%d/orders", shop.Business.ID)
		if err := c.request(ctx, http.MethodPost, path, "50", token, payload, &response); err != nil {
			return "", err
		}
		for _, order := range response.Orders {
			if order.Fake {
				continue
			}
			items := make([]Item, 0, len(order.Items))
			for _, item := range order.Items {
				items = append(items, Item(item))
			}
			out = append(out, Order{ID: order.ID, Status: order.Status, Created: order.Created, Items: items})
		}
		return response.Paging.Next, nil
	})
	return out, err
}

func (c Client) stocks(ctx context.Context, id int64) ([]Stock, error) {
	out := []Stock{}
	err := fetchPages(func(token string) (string, error) {
		var response struct {
			Status string `json:"status"`
			Result struct {
				Paging     page `json:"paging"`
				Warehouses []struct {
					ID     int64 `json:"warehouseId"`
					Offers []struct {
						SKU    string `json:"offerId"`
						Stocks []struct {
							Type  string `json:"type"`
							Count int    `json:"count"`
						} `json:"stocks"`
					} `json:"offers"`
				} `json:"warehouses"`
			} `json:"result"`
		}
		path := fmt.Sprintf("/v2/campaigns/%d/offers/stocks", id)
		if err := c.request(ctx, http.MethodPost, path, "100", token, struct{}{}, &response); err != nil {
			return "", err
		}
		if response.Status != "OK" {
			return "", errors.New("ответ Яндекс Маркета не подтверждает получение остатков")
		}
		for _, warehouse := range response.Result.Warehouses {
			for _, offer := range warehouse.Offers {
				row := Stock{WarehouseID: warehouse.ID, SKU: offer.SKU}
				for _, stock := range offer.Stocks {
					if stock.Type == "AVAILABLE" {
						row.Available = new(stock.Count)
						break
					}
				}
				out = append(out, row)
			}
		}
		return response.Result.Paging.Next, nil
	})
	return out, err
}
