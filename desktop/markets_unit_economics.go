package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/ozon"
	"github.com/daniil/kb-engine/internal/domain"
)

type unitEconomicsInput struct {
	Price       string `json:"price"`
	Cost        string `json:"cost"`
	Logistics   string `json:"logistics"`
	LastMile    string `json:"lastMile"`
	Storage     string `json:"storage"`
	Returns     string `json:"returns"`
	Commission  string `json:"commission"`
	Acquiring   string `json:"acquiring"`
	Advertising string `json:"advertising"`
	Tax         string `json:"tax"`
}

type unitEconomicsView struct {
	Profit          string `json:"profit"`
	CostBeforeAds   string `json:"costBeforeAds"`
	Margin          string `json:"margin"`
	ROI             string `json:"roi,omitempty"`
	ROIUnavailable  string `json:"roiUnavailable,omitempty"`
	BreakEven       string `json:"breakEven,omitempty"`
	BreakEvenReason string `json:"breakEvenReason,omitempty"`
}

var unitPercent = regexp.MustCompile(`^[0-9]+([.,][0-9]{1,2})?$`)
var errOzonUnitPriceTimeout = errors.New("Ozon не вернул текущую цену за 15 секунд")

// MarketsOzonUnitPrice reads the current seller price without a period or report.
func (a *App) MarketsOzonUnitPrice(cabinet, article string) (string, error) {
	offer, err := a.MarketsOzonUnitPrices(cabinet, article)
	return offer.Price, err
}

type unitOfferView struct {
	Price string `json:"price"`
	Cost  string `json:"cost"`
}

// MarketsOzonUnitPrices returns a current offer without writing to the local cost ledger.
func (a *App) MarketsOzonUnitPrices(cabinet, article string) (unitOfferView, error) {
	article = strings.TrimSpace(article)
	if article == "" || len(article) > 256 {
		return unitOfferView{}, errors.New("у товара нет действительного артикула продавца")
	}
	ctx, cancel := context.WithTimeoutCause(a.ctx, 15*time.Second, errOzonUnitPriceTimeout)
	defer cancel()
	client, _, err := a.settings.ozonCabinet(cabinet, ozon.DefaultURL, nil)
	if err != nil {
		return unitOfferView{}, err
	}
	offer, err := client.ProductPrices(ctx, article)
	if err != nil {
		if errors.Is(context.Cause(ctx), errOzonUnitPriceTimeout) {
			return unitOfferView{}, errOzonUnitPriceTimeout
		}
		return unitOfferView{}, ozonErr("Цены товаров Ozon", err)
	}
	result := unitOfferView{Price: offer.Price.String()}
	if offer.Cost != nil {
		result.Cost = offer.Cost.String()
	}
	return result, nil
}

// MarketsUnitReturnReserve previews the default reserve for entered logistics.
func (a *App) MarketsUnitReturnReserve(logistics string) string {
	amount, err := domain.ParseMoney(logistics)
	if err != nil || amount.Kopecks() < 0 {
		return ""
	}
	reserve := domain.UnitReturnReserve(amount).String()
	return strings.TrimSuffix(strings.TrimRight(reserve, "0"), ".")
}

// MarketsUnitEconomics estimates one sale from the scenario in the product card.
func (a *App) MarketsUnitEconomics(raw unitEconomicsInput) (unitEconomicsView, error) {
	in, err := parseUnitEconomics(raw)
	if err != nil {
		return unitEconomicsView{}, err
	}
	result, err := domain.NewUnitEconomics(in)
	if err != nil {
		return unitEconomicsView{}, err
	}
	return viewUnitEconomics(result), nil
}

func parseUnitEconomics(raw unitEconomicsInput) (domain.UnitEconomicsInput, error) {
	var in domain.UnitEconomicsInput
	for _, entry := range []struct {
		name, text string
		target     *domain.Money
		required   bool
	}{
		{"цена", raw.Price, &in.Price, true},
		{"себестоимость", raw.Cost, &in.Cost, true},
		{"логистика", raw.Logistics, &in.Logistics, false},
		{"последняя миля", raw.LastMile, &in.LastMile, false},
		{"хранение", raw.Storage, &in.Storage, false},
		{"резерв на возвраты", raw.Returns, &in.Returns, false},
	} {
		if strings.TrimSpace(entry.text) == "" && !entry.required {
			continue
		}
		amount, err := domain.ParseMoney(entry.text)
		if err != nil {
			return domain.UnitEconomicsInput{}, fmt.Errorf("%s: введите сумму в рублях, до двух знаков после запятой", entry.name)
		}
		*entry.target = amount
	}
	for _, entry := range []struct {
		name, text string
		target     *int64
	}{
		{"комиссия", raw.Commission, &in.CommissionBP},
		{"эквайринг", raw.Acquiring, &in.AcquiringBP},
		{"реклама", raw.Advertising, &in.AdvertisingBP},
		{"налог", raw.Tax, &in.TaxBP},
	} {
		value := strings.TrimSpace(entry.text)
		if value == "" {
			continue
		}
		if !unitPercent.MatchString(value) {
			return domain.UnitEconomicsInput{}, fmt.Errorf("%s: введите процент с точностью до двух знаков", entry.name)
		}
		// Two decimal places in a percentage correspond to one basis point.
		rate, err := domain.ParseMoney(value)
		if err != nil {
			return domain.UnitEconomicsInput{}, fmt.Errorf("%s: введите процент от 0 до 100", entry.name)
		}
		*entry.target = rate.Kopecks()
	}
	return in, nil
}

func viewUnitEconomics(result *domain.UnitEconomics) unitEconomicsView {
	view := unitEconomicsView{
		Profit: result.Profit().String(), CostBeforeAds: result.CostBeforeAds().String(),
		Margin: strconv.FormatFloat(result.Margin(), 'f', 2, 64),
	}
	if roi, ok := result.ROI(); ok {
		view.ROI = strconv.FormatFloat(roi, 'f', 2, 64)
	} else {
		view.ROIUnavailable = "себестоимость равна нулю"
	}
	if price, err := result.BreakEvenPrice(); err == nil {
		view.BreakEven = price.String()
	} else {
		view.BreakEvenReason = err.Error()
	}
	return view
}
