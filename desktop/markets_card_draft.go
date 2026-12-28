package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/mpstats"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

type marketDraftOwn struct {
	Title       string `json:"title"`
	Article     string `json:"article"`
	Description string `json:"description"`
	Color       string `json:"color"`
	Gender      string `json:"gender"`
	Hashtags    string `json:"hashtags"`
	Dimensions  string `json:"dimensions"`
	Weight      string `json:"weight"`
}

func (a *App) MarketsDraftOwn(cabinet, kind, value string) (marketDraftOwn, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 256 || (kind != "sku" && kind != "article") {
		return marketDraftOwn{}, errors.New("укажите SKU или артикул товара")
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	client, _, err := a.settings.ozonCabinet(cabinet, ozon.DefaultURL, nil)
	if err != nil {
		return marketDraftOwn{}, err
	}
	var card ozon.Card
	if kind == "sku" {
		if id, err := strconv.ParseInt(value, 10, 64); err != nil || id <= 0 {
			return marketDraftOwn{}, errors.New("укажите числовой SKU Ozon")
		}
		card, err = client.Card(ctx, value)
	} else {
		card, err = client.CardByArticle(ctx, value)
	}
	if errors.Is(err, ozon.ErrNoCard) {
		return marketDraftOwn{}, errors.New("товар не найден в выбранном магазине")
	}
	if err != nil {
		return marketDraftOwn{}, ozonErr("Ozon", err)
	}
	result := marketDraftOwn{Title: card.Name, Article: card.Article, Description: card.Annotation,
		Color: card.Color, Gender: card.Gender, Hashtags: card.Hashtags}
	if card.Width > 0 && card.Height > 0 && card.Depth > 0 && card.DimensionUnit != "" {
		result.Dimensions = fmt.Sprintf("%g × %g × %g %s", card.Width, card.Height, card.Depth, card.DimensionUnit)
	}
	if card.Weight > 0 && card.WeightUnit != "" {
		result.Weight = fmt.Sprintf("%g %s", card.Weight, card.WeightUnit)
	}
	return result, nil
}

type marketDraftAnalog struct {
	SKU    string  `json:"sku"`
	Title  string  `json:"title"`
	Seller string  `json:"seller"`
	Brand  string  `json:"brand,omitempty"`
	Price  float64 `json:"price,omitzero"`
	Photos int     `json:"photos"`
}

type marketDraftResearch struct {
	Niche string              `json:"niche"`
	Note  string              `json:"note,omitempty"`
	Items []marketDraftAnalog `json:"items"`
}

// MarketsDraftResearch searches the connected MPStats niche or uses a reference
// SKU to determine it. Queries by name narrow the ranked sample from that niche.
func (a *App) MarketsDraftResearch(sku, niche, query string) (marketDraftResearch, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
	defer cancel()
	research, err := markets.DraftResearch(ctx, sku, niche, query, func() (markets.DraftResearchSource, error) {
		client, connID, err := a.settings.mpstatsFirst(nil)
		if err != nil {
			return markets.DraftResearchSource{}, err
		}
		mcp := mpstats.MCP{URL: a.settings.mcpBase(), Token: client.Token}
		return a.settings.draftResearchSource(mcp, connID), nil
	})
	result := marketDraftResearch{Niche: research.Niche, Note: research.Note}
	if research.Items != nil {
		result.Items = make([]marketDraftAnalog, len(research.Items))
		for i, item := range research.Items {
			result.Items[i] = marketDraftAnalog{SKU: item.SKU, Title: item.Title, Seller: item.Seller,
				Brand: item.Brand, Price: item.Price, Photos: item.Photos}
		}
	}
	return result, err
}

// draftResearchSource keeps the desktop reader behind the use case's source contract.
func (f *folderSettings) draftResearchSource(mcp mpstats.MCP, connID string) markets.DraftResearchSource {
	mcp.SingleAttempt = true
	return markets.DraftResearchSource{
		Card: func(ctx context.Context, id int64) (markets.DraftReference, error) {
			card, cached := f.cachedMPStatsCard(connID, id)
			if !cached {
				var err error
				card, err = mcp.Card(ctx, id)
				if err != nil {
					return markets.DraftReference{}, draftLookupError("Карточка товара", err)
				}
			}
			return markets.DraftReference{Title: card.Name, Niche: card.Niche, Brand: card.Brand,
				Seller: card.Seller, Photos: card.Photos}, nil
		},
		NicheProducts: func(ctx context.Context, path string) ([]markets.NicheProduct, error) {
			products, err := f.loadNicheProducts(ctx, mcp, connID, path, false)
			if err != nil {
				return nil, draftLookupError("Товары ниши", err)
			}
			return products, nil
		},
	}
}

// Only controlled messages reach the draft, including partial results.
func draftLookupError(stage string, err error) error {
	var reason string
	switch {
	case errors.Is(err, mpstats.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		reason = "истекло время ожидания ответа MPStats. Проверьте расход квоты перед повтором."
	case errors.Is(err, mpstats.ErrDropped):
		reason = "соединение с MPStats прервалось. Проверьте расход квоты перед повтором."
	case errors.Is(err, mpstats.ErrNotFound):
		reason = "MPStats не нашел данные."
	case errors.Is(err, mpstats.ErrUnauthorized), errors.Is(err, mpstats.ErrForbidden), errors.Is(err, mpstats.ErrQuota):
		reason = mpstatsMessage(err)
	case errors.Is(err, context.Canceled):
		reason = "поиск отменен."
	default:
		reason = cmp.Or(networkNote(err), "не удалось получить корректный ответ MPStats. Проверьте подключение и квоту.")
	}
	return errors.New(stage + " · " + reason)
}
