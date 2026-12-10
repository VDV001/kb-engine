package domain

import (
	"errors"
	"fmt"
	"math"
)

// ErrInvalidUnitEconomics means the inputs cannot describe a single sale.
var ErrInvalidUnitEconomics = errors.New("юнит-экономика")

var (
	// ErrUnitBreakEvenRates marks a scenario without positive contribution from a higher price.
	ErrUnitBreakEvenRates = errors.New("сумма процентных расходов составляет 100% или больше")
	// ErrUnitBreakEvenRange marks a break-even price outside the supported money range.
	ErrUnitBreakEvenRange = errors.New("цена безубыточности выходит за предел суммы")
)

const unitRateWhole int64 = 10_000

// UnitEconomicsInput describes one completed sale. Fixed expenses are amounts
// per sale, percentage expenses are basis points of the sale price.
type UnitEconomicsInput struct {
	Price, Cost, Logistics, LastMile, Storage, Returns Money
	CommissionBP, AcquiringBP, AdvertisingBP, TaxBP    int64
}

// UnitEconomics is a validated estimate of the profit on one completed sale.
type UnitEconomics struct {
	price, profit, cost, costBeforeAds Money
	fixed                              int64
	rates                              [4]int64
}

// NewUnitEconomics deducts fixed expenses and rounds each percentage expense to
// kopecks. Costs may exceed revenue, in which case the sale makes a loss.
func NewUnitEconomics(in UnitEconomicsInput) (*UnitEconomics, error) {
	price := in.Price.Kopecks()
	if price <= 0 {
		return nil, fmt.Errorf("%w: цена должна быть больше нуля", ErrInvalidUnitEconomics)
	}

	var total int64
	add := func(name string, amount int64) error {
		if amount < 0 {
			return fmt.Errorf("%w: %s: сумма не может быть меньше нуля", ErrInvalidUnitEconomics, name)
		}
		if amount > math.MaxInt64-total {
			return fmt.Errorf("%w: сумма расходов слишком велика", ErrInvalidUnitEconomics)
		}
		total += amount
		return nil
	}
	for _, entry := range []struct {
		name  string
		value Money
	}{
		{"себестоимость", in.Cost}, {"логистика", in.Logistics},
		{"последняя миля", in.LastMile}, {"хранение", in.Storage}, {"резерв на возвраты", in.Returns},
	} {
		if err := add(entry.name, entry.value.Kopecks()); err != nil {
			return nil, err
		}
	}
	fixed := total
	var rates [4]int64
	for i, entry := range [...]struct {
		name string
		rate int64
	}{
		{"комиссия", in.CommissionBP}, {"эквайринг", in.AcquiringBP},
		{"реклама", in.AdvertisingBP}, {"налог", in.TaxBP},
	} {
		if entry.rate < 0 || entry.rate > unitRateWhole {
			return nil, fmt.Errorf("%w: %s: ставка должна быть от 0 до 100 %%", ErrInvalidUnitEconomics, entry.name)
		}
		rates[i] = entry.rate
		if err := add(entry.name, roundedUnitFee(price, entry.rate)); err != nil {
			return nil, err
		}
	}
	return &UnitEconomics{
		price: in.Price, profit: NewMoney(price - total), cost: in.Cost,
		costBeforeAds: NewMoney(total - roundedUnitFee(price, in.AdvertisingBP)), fixed: fixed, rates: rates,
	}, nil
}

func roundedUnitFee(price, rate int64) int64 {
	// Split the price before multiplying to avoid overflowing int64.
	return price/unitRateWhole*rate + (price%unitRateWhole*rate+unitRateWhole/2)/unitRateWhole
}

// UnitReturnReserve estimates returns as half the direct logistics cost.
func UnitReturnReserve(logistics Money) Money {
	return NewMoney(roundedUnitFee(logistics.Kopecks(), unitRateWhole/2))
}

// Profit returns the net amount left from one sale under the supplied assumptions.
func (e *UnitEconomics) Profit() Money { return e.profit }

// CostBeforeAds is the validated per-sale cost excluding the calculated ad fee.
// An advertising report may apply its observed spend separately.
func (e *UnitEconomics) CostBeforeAds() Money { return e.costBeforeAds }

// Margin returns profit as a percentage of the sale price.
func (e *UnitEconomics) Margin() float64 {
	return float64(e.profit.Kopecks()) * 100 / float64(e.price.Kopecks())
}

// ROI returns profit as a percentage of the acquisition cost of one sale.
// A zero acquisition cost gives no defined percentage.
func (e *UnitEconomics) ROI() (float64, bool) {
	if e.cost.IsZero() {
		return 0, false
	}
	return float64(e.profit.Kopecks()) * 100 / float64(e.cost.Kopecks()), true
}

// BreakEvenPrice returns the first positive price from which all higher prices
// also cover the supplied expenses. Profit at adjacent kopecks is not
// monotonic because each percentage fee is rounded independently.
func (e *UnitEconomics) BreakEvenPrice() (Money, error) {
	gain := unitRateWhole
	for _, rate := range e.rates {
		gain -= rate
	}
	if gain <= 0 {
		return Money{}, ErrUnitBreakEvenRates
	}
	var lastLoss int64
	for remainder := range unitRateWhole {
		left := remainder
		for _, rate := range e.rates {
			left -= roundedUnitFee(remainder, rate)
		}
		if left >= e.fixed {
			continue
		}
		// Adding 10,000 kopecks to a price increases the amount left by
		// exactly gain. Each remainder thus has its own arithmetic series.
		maxBlocks := (math.MaxInt64 - remainder) / unitRateWhole
		if maxBlocks*gain+left < e.fixed {
			lastLoss = max(lastLoss, maxBlocks*unitRateWhole+remainder)
			continue
		}
		// The bound above also proves that e.fixed-left fits in int64.
		lossBlocks := (e.fixed - left - 1) / gain
		lastLoss = max(lastLoss, lossBlocks*unitRateWhole+remainder)
	}
	if lastLoss == math.MaxInt64 {
		return Money{}, ErrUnitBreakEvenRange
	}
	return NewMoney(lastLoss + 1), nil
}
