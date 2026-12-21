package ozonads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// BidSnapshot contains configured and competitive CPC bids in rubles by SKU.
// The two reads can fail independently, and completed pages/batches are retained.
type BidSnapshot struct {
	Current, Competitive       map[string]string
	Members                    map[string]bool
	CurrentErr, CompetitiveErr error
}

// Membership distinguishes an unknown product list from absence in a complete snapshot.
func (b BidSnapshot) Membership(sku string) *bool {
	if b.Members[sku] {
		return new(true)
	}
	if b.CurrentErr != nil || len(b.Members) == 0 {
		return nil
	}
	return new(false)
}

type bidRecord struct {
	SKU json.Number `json:"sku"`
	Bid json.Number `json:"bid"`
}

// Bids reads a snapshot for report SKUs, using one Performance API session.
func (c Client) Bids(ctx context.Context, campaignID string, skus []string) BidSnapshot {
	var snapshot BidSnapshot
	if len(skus) == 0 {
		return snapshot
	}
	if !validID(campaignID) {
		err := errors.New("неверный идентификатор кампании Ozon")
		return BidSnapshot{CurrentErr: err, CompetitiveErr: err}
	}
	s, err := c.authorize(ctx)
	if err != nil {
		return BidSnapshot{CurrentErr: err, CompetitiveErr: err}
	}
	path := "/api/client/campaign/" + campaignID
	var wg sync.WaitGroup
	wg.Go(func() {
		snapshot.Members = make(map[string]bool)
		snapshot.Current, snapshot.CurrentErr = s.currentBids(ctx, path, snapshot.Members)
	})
	wg.Go(func() {
		snapshot.Competitive, snapshot.CompetitiveErr = s.competitiveBids(ctx, path, campaignID, skus)
	})
	wg.Wait()
	return snapshot
}

func (s session) currentBids(ctx context.Context, path string, members map[string]bool) (map[string]string, error) {
	out := make(map[string]string)
	const pageSize = 100
	// ponytail: read at most 5,000 campaign products. If Ozon lifts its campaign
	// limit above that, replace the bound with the API's pagination metadata.
	const maxPages = 50
	for page := 1; page <= maxPages+1; page++ {
		query := url.Values{"page": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(pageSize)}}
		var data struct {
			Products []bidRecord `json:"products"`
		}
		if err := s.readJSON(ctx, http.MethodGet, path+"/v2/products?"+query.Encode(), nil, &data); err != nil {
			return out, err
		}
		if page > maxPages && len(data.Products) != 0 {
			return out, errors.New("сервер Ozon вернул слишком много страниц товаров")
		}
		if data.Products == nil {
			return out, errors.New("нет данных о составе кампании Ozon")
		}
		for _, item := range data.Products {
			if validID(item.SKU.String()) {
				members[item.SKU.String()] = true
			}
		}
		if err := collectBids(out, data.Products); err != nil {
			return out, err
		}
		if len(data.Products) < pageSize {
			return out, nil
		}
	}
	return out, nil
}

func (s session) competitiveBids(ctx context.Context, path, campaignID string, skus []string) (map[string]string, error) {
	out := make(map[string]string)
	seen := make(map[string]bool, len(skus))
	unique := make([]string, 0, len(skus))
	for _, sku := range skus {
		if validID(sku) && !seen[sku] {
			seen[sku] = true
			unique = append(unique, sku)
		}
	}
	for batch := range slices.Chunk(unique, 200) {
		query := url.Values{"skus": batch}
		var data struct {
			CampaignID json.Number `json:"campaignId"`
			Bids       []bidRecord `json:"bids"`
		}
		if err := s.readJSON(ctx, http.MethodGet, path+"/products/bids/competitive?"+query.Encode(), nil, &data); err != nil {
			return out, err
		}
		if data.CampaignID.String() != campaignID {
			return out, errors.New("сервер Ozon вернул конкурентные ставки другой кампании или не указал её ID")
		}
		if err := collectBids(out, data.Bids); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Ozon returns CPC bids in millionths of a ruble. An absent bid or a zero
// competitive bid carries no price; preserve the precision of positive bids.
func collectBids(out map[string]string, records []bidRecord) error {
	for _, record := range records {
		sku, bid := record.SKU.String(), record.Bid.String()
		if !validID(sku) {
			return errors.New("сервер Ozon вернул неверный SKU в списке ставок")
		}
		if bid == "" {
			continue
		}
		micros, err := strconv.ParseUint(bid, 10, 64)
		if err != nil {
			return errors.New("сервер Ozon вернул неверную ставку")
		}
		if micros > 0 {
			value := fmt.Sprintf("%d.%06d", micros/1_000_000, micros%1_000_000)
			out[sku] = strings.TrimRight(strings.TrimRight(value, "0"), ".")
		}
	}
	return nil
}
