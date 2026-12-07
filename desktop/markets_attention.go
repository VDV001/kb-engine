package main

import (
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

type attentionView struct {
	markets.AttentionResult
	AdsError  string `json:"adsError,omitempty"`
	ShopError string `json:"shopError,omitempty"`
}

// MarketsOzonAttention reads only the selected cabinets' saved snapshots.
// Seller API and Performance API connections have independent identities.
func (a *App) MarketsOzonAttention(shopID, adsID string) attentionView {
	return a.ozonAttentionAt(time.Now(), shopID, adsID)
}

func (a *App) ozonAttentionAt(now time.Time, shopID, adsID string) attentionView {
	var view attentionView
	var shop *markets.AttentionShop
	var ads *markets.AttentionAds
	if shopID != "" {
		if _, _, err := a.settings.ozonCabinet(shopID, "", nil); err != nil {
			view.ShopError = err.Error()
		} else if load, ok := a.settings.loadOf(shopID); ok {
			shop, err = attentionShop(load)
			if err != nil {
				view.ShopError = err.Error()
			}
		}
	}
	if adsID != "" {
		report, err := a.MarketsOzonAdsLast(adsID)
		if err != nil {
			view.AdsError = err.Error()
		} else if report != nil {
			ads = attentionAds(report)
		}
	}
	// ponytail: only the latest report for one campaign is saved by the ads
	// adapter. Expand coverage by keeping reports by campaign before aggregating.
	view.AttentionResult = markets.EvaluateAttention(now.In(moscow),
		markets.AttentionPolicy{MaxAge: 48 * time.Hour}, ads, shop)
	return view
}

func attentionAds(report *adsReportView) *markets.AttentionAds {
	if report.Model != "CPC" {
		return nil
	}
	out := &markets.AttentionAds{
		Window:   markets.AttentionWindow{From: report.From, To: report.To, LoadedAt: report.LoadedAt},
		Campaign: report.Campaign, Rows: make([]markets.AttentionAd, 0, len(report.Rows)),
	}
	for _, row := range report.Rows {
		spend, err := domain.ParseMoney(row.Spend)
		orders := row.Orders
		if err != nil {
			orders = nil
		}
		out.Rows = append(out.Rows, markets.AttentionAd{SKU: row.SKU, Spend: spend, Orders: orders})
	}
	return out
}

func attentionShop(load shopLoad) (*markets.AttentionShop, error) {
	from, to := lastDays(load), load.To
	report, err := markets.OzonShop(markets.PostingsIn(load.Posts, from, to), load.Stock, from, to)
	if err != nil {
		return nil, err
	}
	out := &markets.AttentionShop{
		Window: markets.AttentionWindow{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), LoadedAt: load.At},
		Days:   report.PeriodDays, Rows: make([]markets.AttentionStock, 0, len(report.Products)),
	}
	for _, gap := range load.Gaps {
		if !gap.From.After(to) && !gap.To.Before(from) {
			out.HasGaps = true
			break
		}
	}
	known := make(map[string]struct{}, len(load.Stock))
	for _, row := range load.Stock {
		known[row.SKU] = struct{}{}
	}
	for _, product := range report.Products {
		d := product.Data()
		row := markets.AttentionStock{SKU: d.SKU, Ordered: d.Ordered, Cancelled: d.Cancelled}
		if _, ok := known[d.SKU]; ok {
			row.Available = new(d.Stock)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}
