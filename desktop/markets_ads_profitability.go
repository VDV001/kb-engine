package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

type adsProfitabilityInput struct {
	SKU             string  `json:"sku"`
	Spend           string  `json:"spend"`
	Sales           string  `json:"sales"`
	SoldUnits       *uint64 `json:"soldUnits"`
	CostPerUnit     string  `json:"costPerUnit"`
	Clicks          uint64  `json:"clicks"`
	CurrentBid      string  `json:"currentBid"`
	ModelAttributed bool    `json:"modelAttributed"`
	ModelSoldUnits  *uint64 `json:"modelSoldUnits"`
	ModelCosts      string  `json:"modelCosts"`
}

type adsProfitabilityView struct {
	Outcome               domain.CPCProfitOutcome `json:"outcome"`
	Missing               domain.CPCProfitMissing `json:"missing,omitempty"`
	Spend                 string                  `json:"spend"`
	Sales                 string                  `json:"sales,omitempty"`
	DRR                   *float64                `json:"drr,omitzero"`
	ContributionBeforeAds string                  `json:"contributionBeforeAds,omitempty"`
	ProfitAfterAds        string                  `json:"profitAfterAds,omitempty"`
	Limited               bool                    `json:"limited"`
}

type adsBidAdviceView struct {
	Action    domain.CPCBidAction `json:"action"`
	Current   string              `json:"current,omitempty"`
	BreakEven string              `json:"breakEven,omitempty"`
	Lower     string              `json:"lower,omitempty"`
	Upper     string              `json:"upper,omitempty"`
	MinClicks int                 `json:"minClicks"`
	MinUnits  int                 `json:"minUnits"`
	LowerPct  int                 `json:"lowerPct"`
	UpperPct  int                 `json:"upperPct"`
}

type adsProfitabilityComparison struct {
	Bid      adsBidAdviceView     `json:"bid"`
	Product  adsProfitabilityView `json:"product"`
	Campaign adsProfitabilityView `json:"campaign"`
}

// MarketsOzonAdsProfitability calculates the selected SKU and campaign totals
// from the displayed report and the user's cost assumptions. It has no API I/O.
func (a *App) MarketsOzonAdsProfitability(rows []adsProfitabilityInput, selected string) (adsProfitabilityComparison, error) {
	if len(rows) == 0 || selected == "" {
		return adsProfitabilityComparison{}, errors.New("выберите товар из отчета")
	}
	inputs := make([]domain.CPCProfitInput, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	var selectedInput *domain.CPCProfitInput
	var selectedRow adsProfitabilityInput
	for _, row := range rows {
		if _, duplicate := seen[row.SKU]; duplicate {
			return adsProfitabilityComparison{}, fmt.Errorf("в отчете больше одной строки для SKU %s", row.SKU)
		}
		seen[row.SKU] = struct{}{}
		input, err := parseAdsProfitability(row)
		if err != nil {
			return adsProfitabilityComparison{}, fmt.Errorf("SKU %s: %w", row.SKU, err)
		}
		inputs = append(inputs, input)
		if row.SKU == selected {
			selectedInput = new(input)
			selectedRow = row
		}
	}
	if selectedInput == nil {
		return adsProfitabilityComparison{}, errors.New("в отчете нет выбранного SKU")
	}
	product, err := domain.CPCProfitability(*selectedInput)
	if err != nil {
		return adsProfitabilityComparison{}, err
	}
	campaign, err := domain.CPCProfitability(inputs...)
	if err != nil {
		return adsProfitabilityComparison{}, err
	}
	return adsProfitabilityComparison{
		Product: profitabilityView(product), Campaign: profitabilityView(campaign),
		Bid: bidAdviceView(product, selectedRow),
	}, nil
}

func bidAdviceView(profit domain.CPCProfitResult, row adsProfitabilityInput) adsBidAdviceView {
	advice := domain.RecommendCPCBid(profit, row.Clicks, row.CurrentBid)
	view := adsBidAdviceView{
		Action: advice.Action, Current: advice.Current,
		MinClicks: domain.CPCBidMinClicks, MinUnits: domain.CPCBidMinUnits,
		LowerPct: domain.CPCBidLowerPct, UpperPct: domain.CPCBidUpperPct,
	}
	if advice.Action == domain.CPCBidKeep || advice.Action == domain.CPCBidLower {
		view.BreakEven = advice.BreakEven.String()
		view.Lower = advice.Lower.String()
		view.Upper = advice.Upper.String()
	}
	return view
}

func parseAdsProfitability(raw adsProfitabilityInput) (domain.CPCProfitInput, error) {
	in := domain.CPCProfitInput{
		SoldUnits: raw.SoldUnits, ModelAttributed: raw.ModelAttributed, ModelSoldUnits: raw.ModelSoldUnits,
	}
	var err error
	in.Spend, err = domain.ParseMoney(raw.Spend)
	if err != nil {
		return in, errors.New("расход не читается")
	}
	in.Sales, err = adsProfitabilityMoney(raw.Sales)
	if err != nil {
		return in, errors.New("сумма продаж в продвижении не читается")
	}
	in.CostPerUnit, err = adsProfitabilityMoney(raw.CostPerUnit)
	if err != nil {
		return in, errors.New("введите затраты от 0 ₽, до двух знаков после запятой")
	}
	in.ModelCosts, err = adsProfitabilityMoney(raw.ModelCosts)
	if err != nil {
		return in, errors.New("введите сумму затрат на проданные модели от 0 ₽, до двух знаков после запятой")
	}
	return in, nil
}

func adsProfitabilityMoney(raw string) (*domain.Money, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	amount, err := domain.ParseMoney(raw)
	if err != nil || amount.Kopecks() < 0 {
		return nil, errors.New("ожидается сумма от нуля")
	}
	return new(amount), nil
}

func profitabilityView(result domain.CPCProfitResult) adsProfitabilityView {
	return adsProfitabilityView{
		Outcome: result.Outcome, Missing: result.Missing,
		Spend: result.Spend.String(), Sales: formatOptionalMoney(result.Sales), DRR: result.DRR,
		ContributionBeforeAds: formatOptionalMoney(result.ContributionBeforeAds),
		ProfitAfterAds:        formatOptionalMoney(result.ProfitAfterAds),
		Limited:               result.Limited,
	}
}

func formatOptionalMoney(amount *domain.Money) string {
	if amount == nil {
		return ""
	}
	return amount.String()
}
