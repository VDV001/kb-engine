package markets_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestDraftResearchEnrichesReferencePrice(t *testing.T) {
	products := []markets.NicheProduct{
		{SKU: 0, Name: "Детская футболка"},
		{SKU: 90, Name: "Детская рубашка"},
		{SKU: 42, Name: "Другое имя"},
		{SKU: 100, Name: "ФУТБОЛКА детская", Seller: "Магазин", Price: 123, Photos: 2},
		{SKU: 100, Name: "Детская футболка", Price: 321},
	}
	for sku := int64(101); sku <= 111; sku++ {
		products = append(products, markets.NicheProduct{SKU: sku, Name: "Детская футболка"})
	}
	products = append(products,
		markets.NicheProduct{SKU: 42, Name: "Другое имя", Price: 799.50},
		markets.NicheProduct{SKU: 42, Name: "Другое имя", Price: 900},
	)
	ctx := t.Context()
	got, err := markets.DraftResearch(ctx, " 0042 ", " другая ниша ", " ДЕТСКАЯ  футболка ", func() (markets.DraftResearchSource, error) {
		return markets.DraftResearchSource{
			Card: func(gotCtx context.Context, sku int64) (markets.DraftReference, error) {
				if gotCtx != ctx || sku != 42 {
					t.Fatalf("card context = %v, SKU = %d", gotCtx, sku)
				}
				return markets.DraftReference{Title: "Карточка", Niche: "Одежда/Футболки", Brand: "Бренд", Seller: "Продавец", Photos: 5}, nil
			},
			NicheProducts: func(gotCtx context.Context, niche string) ([]markets.NicheProduct, error) {
				if gotCtx != ctx || niche != "Одежда/Футболки" {
					t.Fatalf("products context = %v, niche = %q", gotCtx, niche)
				}
				return products, nil
			},
		}, nil
	})
	if err != nil || got.Niche != "Одежда/Футболки" || got.Note != "" || len(got.Items) != 12 {
		t.Fatalf("DraftResearch = %+v, %v", got, err)
	}
	want := markets.DraftAnalog{SKU: "0042", Title: "Карточка", Brand: "Бренд", Seller: "Продавец", Price: 799.50, Photos: 5}
	if got.Items[0] != want {
		t.Errorf("reference = %+v, want %+v", got.Items[0], want)
	}
	wantAnalog := markets.DraftAnalog{SKU: "100", Title: "ФУТБОЛКА детская", Seller: "Магазин", Price: 123, Photos: 2}
	if got.Items[1] != wantAnalog || got.Items[2].SKU != "101" || got.Items[11].SKU != "110" {
		t.Errorf("analog selection = %+v", got.Items[1:])
	}
}

func TestDraftResearchFallbacks(t *testing.T) {
	loadErr := errors.New("MPStats недоступен")
	reference := markets.DraftAnalog{SKU: "42", Title: "Карточка"}
	empty := []markets.DraftAnalog{}
	for _, tc := range []struct {
		name, sku, niche, query, cardNiche string
		connectErr, cardErr, productsErr   error
		calls, errText                     string
		want                               markets.DraftResearchResult
	}{
		{name: "missing input", errText: "укажите нишу MPStats или SKU аналога"},
		{name: "oversized niche", sku: "42", niche: strings.Repeat("x", 513), errText: "укажите нишу MPStats или SKU аналога"},
		{name: "oversized query", sku: "42", query: strings.Repeat("x", 257), errText: "укажите нишу MPStats или SKU аналога"},
		{name: "connection error before SKU validation", sku: "bad", connectErr: loadErr, calls: "connect ", errText: loadErr.Error()},
		{name: "invalid SKU", sku: "0", niche: "Готовая ниша", calls: "connect ", errText: "укажите числовой SKU аналога", want: markets.DraftResearchResult{Items: empty}},
		{name: "card error", sku: "42", cardErr: loadErr, calls: "connect card ", errText: loadErr.Error(), want: markets.DraftResearchResult{Items: empty}},
		{name: "card without niche", sku: "42", niche: "Введённая ниша", calls: "connect card ", want: markets.DraftResearchResult{
			Note: "MPStats не указал нишу. Вы можете отдельно ввести путь ниши.", Items: []markets.DraftAnalog{reference},
		}},
		{name: "niche error after card", sku: "42", cardNiche: "Ниша", productsErr: loadErr, calls: "connect card products ", want: markets.DraftResearchResult{
			Niche: "Ниша", Note: loadErr.Error(), Items: []markets.DraftAnalog{reference},
		}},
		{name: "niche error without card", niche: "Ниша", productsErr: loadErr, calls: "connect products ", errText: loadErr.Error(), want: markets.DraftResearchResult{Niche: "Ниша", Items: empty}},
		{name: "reference absent from sample", sku: "42", cardNiche: "Ниша", calls: "connect card products ", want: markets.DraftResearchResult{
			Niche: "Ниша", Items: []markets.DraftAnalog{reference},
		}},
		{name: "empty niche", niche: " Ниша ", calls: "connect products ", want: markets.DraftResearchResult{Niche: "Ниша", Items: empty}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls strings.Builder
			got, err := markets.DraftResearch(t.Context(), tc.sku, tc.niche, tc.query, func() (markets.DraftResearchSource, error) {
				calls.WriteString("connect ")
				return markets.DraftResearchSource{
					Card: func(context.Context, int64) (markets.DraftReference, error) {
						calls.WriteString("card ")
						return markets.DraftReference{Title: "Карточка", Niche: tc.cardNiche}, tc.cardErr
					},
					NicheProducts: func(context.Context, string) ([]markets.NicheProduct, error) {
						calls.WriteString("products ")
						return nil, tc.productsErr
					},
				}, tc.connectErr
			})
			if (err == nil && tc.errText != "") || (err != nil && err.Error() != tc.errText) {
				t.Errorf("error = %v, want %q", err, tc.errText)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("result = %+v, want %+v", got, tc.want)
			}
			if calls.String() != tc.calls {
				t.Errorf("calls = %q, want %q", calls.String(), tc.calls)
			}
		})
	}
}
