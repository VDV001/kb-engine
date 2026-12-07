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
		id, analog, cardNiche, err := draftReference(ctx, source, sku)
		if err != nil {
			return result, err
		}
		reference, niche = id, cardNiche
		result.Items = append(result.Items, analog)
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
		result.Items[0].Price = draftReferencePrice(products, reference)
	}
	result.Items = appendDraftAnalogs(result.Items, products, reference, strings.Fields(strings.ToLower(query)))
	return result, nil
}

func draftReference(ctx context.Context, source DraftResearchSource, sku string) (int64, DraftAnalog, string, error) {
	reference, err := strconv.ParseInt(sku, 10, 64)
	if err != nil || reference <= 0 {
		return 0, DraftAnalog{}, "", errors.New("укажите числовой SKU аналога")
	}
	card, err := source.Card(ctx, reference)
	if err != nil {
		return 0, DraftAnalog{}, "", err
	}
	return reference, DraftAnalog{SKU: sku, Title: card.Title, Brand: card.Brand, Seller: card.Seller, Photos: card.Photos}, card.Niche, nil
}

// The reference price comes from the full sample, before query and limit.
func draftReferencePrice(products []NicheProduct, reference int64) float64 {
	position := slices.IndexFunc(products, func(product NicheProduct) bool {
		return product.SKU == reference && product.Price > 0
	})
	if position < 0 {
		return 0
	}
	return products[position].Price
}

func appendDraftAnalogs(items []DraftAnalog, products []NicheProduct, reference int64, words []string) []DraftAnalog {
	seen := map[int64]bool{reference: true}
	for _, product := range products {
		if len(items) == 12 {
			break
		}
		if product.SKU <= 0 || seen[product.SKU] || !draftTitleMatches(product.Name, words) {
			continue
		}
		seen[product.SKU] = true
		items = append(items, DraftAnalog{SKU: strconv.FormatInt(product.SKU, 10), Title: product.Name,
			Seller: product.Seller, Price: product.Price, Photos: product.Photos})
	}
	return items
}

func draftTitleMatches(title string, words []string) bool {
	title = strings.ToLower(title)
	for _, word := range words {
		if !strings.Contains(title, word) {
			return false
		}
	}
	return true
}
