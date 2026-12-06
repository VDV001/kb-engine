package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/mpstats"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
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
	sku, niche, query = strings.TrimSpace(sku), strings.TrimSpace(niche), strings.TrimSpace(query)
	if len(niche) > 512 || len(query) > 256 || (sku == "" && niche == "") {
		return marketDraftResearch{}, errors.New("укажите нишу MPStats или SKU аналога")
	}
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
	defer cancel()
	client, connID, err := a.settings.mpstatsFirst(nil)
	if err != nil {
		return marketDraftResearch{}, err
	}
	mcp := mpstats.MCP{URL: a.settings.mcpBase(), Token: client.Token}
	result := marketDraftResearch{Items: []marketDraftAnalog{}}
	var reference int64
	if sku != "" {
		reference, err = strconv.ParseInt(sku, 10, 64)
		if err != nil || reference <= 0 {
			return result, errors.New("укажите числовой SKU аналога")
		}
		card, err := a.settings.mpstatsCard(ctx, mcp, connID, reference, false)
		if err != nil {
			return result, err
		}
		niche = card.Niche
		result.Items = append(result.Items, marketDraftAnalog{SKU: sku, Title: card.Name, Brand: card.Brand, Seller: card.Seller, Photos: card.Photos})
	}
	result.Niche = niche
	if niche == "" {
		result.Note = "MPStats не указал нишу. Вы можете отдельно ввести путь ниши."
		return result, nil
	}
	products, err := a.settings.readNicheProducts(ctx, mcp, connID, niche, false)
	if err != nil {
		if len(result.Items) > 0 {
			result.Note = err.Error()
			return result, nil
		}
		return result, err
	}
	words := strings.Fields(strings.ToLower(query))
	seen := map[int64]bool{reference: true}
	for _, product := range products {
		if len(result.Items) == 12 {
			break
		}
		name := strings.ToLower(product.Name)
		matches := true
		for _, word := range words {
			if !strings.Contains(name, word) {
				matches = false
				break
			}
		}
		if seen[product.SKU] || product.SKU <= 0 || !matches {
			continue
		}
		seen[product.SKU] = true
		result.Items = append(result.Items, marketDraftAnalog{SKU: strconv.FormatInt(product.SKU, 10), Title: product.Name,
			Seller: product.Seller, Price: product.Price, Photos: product.Photos})
	}
	return result, nil
}
