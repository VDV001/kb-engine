package markets

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// DraftReference is the reference card used to find a niche and seed the draft.
type DraftReference struct {
	Title, Niche, Brand, Seller string
	Photos                      int
}

// DraftResearchSource reads the reference card and ranked niche sample from one connection.
type DraftResearchSource struct {
	Card          func(context.Context, int64) (DraftReference, error)
	NicheProducts func(context.Context, string) ([]NicheProduct, error)
}

// DraftAnalog is a candidate for the product draft.
type DraftAnalog struct {
	SKU, Title, Seller, Brand string
	Price                     float64
	Photos                    int
}

// DraftResearchResult contains the niche, candidates and any partial-result note.
type DraftResearchResult struct {
	Niche, Note string
	Items       []DraftAnalog
}

// DraftResearch lists a ranked sample from a niche or the niche of a reference SKU.
func DraftResearch(ctx context.Context, sku, niche, query string, connect func() (DraftResearchSource, error)) (DraftResearchResult, error) {
	sku, niche, query = strings.TrimSpace(sku), strings.TrimSpace(niche), strings.TrimSpace(query)
	if len(niche) > 512 || len(query) > 256 || (sku == "" && niche == "") {
		return DraftResearchResult{}, errors.New("укажите нишу MPStats или SKU аналога")
	}
	source, err := connect()
	if err != nil {
		return DraftResearchResult{}, err
	}
	result := DraftResearchResult{Items: []DraftAnalog{}}
	var reference int64
	if sku != "" {
		reference, err = strconv.ParseInt(sku, 10, 64)
		if err != nil || reference <= 0 {
			return result, errors.New("укажите числовой SKU аналога")
		}
		card, err := source.Card(ctx, reference)
		if err != nil {
			return result, err
		}
		niche = card.Niche
		result.Items = append(result.Items, DraftAnalog{SKU: sku, Title: card.Title, Brand: card.Brand, Seller: card.Seller, Photos: card.Photos})
	}
	result.Niche = niche
	if niche == "" {
		result.Note = "MPStats не указал нишу. Вы можете отдельно ввести путь ниши."
		return result, nil
	}
	products, err := source.NicheProducts(ctx, niche)
	if err != nil {
		if len(result.Items) > 0 {
			result.Note = err.Error()
			return result, nil
		}
		return result, err
	}

	if reference > 0 {
		// The reference price comes from the full sample, before query and limit.
		i := slices.IndexFunc(products, func(product NicheProduct) bool {
			return product.SKU == reference && product.Price > 0
		})
		if i >= 0 {
			result.Items[0].Price = products[i].Price
		}
	}

	words := strings.Fields(strings.ToLower(query))
	seen := map[int64]bool{reference: true}
	for _, product := range products {
		if len(result.Items) == 12 {
			break
		}
		if product.SKU <= 0 || seen[product.SKU] {
			continue
		}
		name := strings.ToLower(product.Name)
		matches := true
		for _, word := range words {
			if !strings.Contains(name, word) {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		seen[product.SKU] = true
		result.Items = append(result.Items, DraftAnalog{SKU: strconv.FormatInt(product.SKU, 10), Title: product.Name,
			Seller: product.Seller, Price: product.Price, Photos: product.Photos})
	}
	return result, nil
}
