package domain

import (
	"errors"
	"fmt"
	"math"
)

// ErrInvalidUnitEconomics means the inputs cannot describe a single sale.
var ErrInvalidUnitEconomics = errors.New("юнит-экономика")

// UnitEconomicsInput describes one completed sale. Fixed expenses are amounts
// per sale, percentage expenses are basis points of the sale price.
type UnitEconomicsInput struct {
	Price, Cost, Logistics, LastMile, Storage, Returns Money
	CommissionBP, AcquiringBP, AdvertisingBP, TaxBP    int64
}

// UnitEconomics is a validated estimate of the profit on one completed sale.
type UnitEconomics struct {
	price, profit Money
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
	for _, entry := range []struct {
		name string
		rate int64
	}{
		{"комиссия", in.CommissionBP}, {"эквайринг", in.AcquiringBP},
		{"реклама", in.AdvertisingBP}, {"налог", in.TaxBP},
	} {
		const whole = 10_000
		if entry.rate < 0 || entry.rate > whole {
			return nil, fmt.Errorf("%w: %s: ставка должна быть от 0 до 100 %%", ErrInvalidUnitEconomics, entry.name)
		}
		// Split the price before multiplying to avoid overflowing int64.
		amount := price/whole*entry.rate + (price%whole*entry.rate+whole/2)/whole
		if err := add(entry.name, amount); err != nil {
			return nil, err
		}
	}
	return &UnitEconomics{price: in.Price, profit: NewMoney(price - total)}, nil
}

// Profit returns the net amount left from one sale under the supplied assumptions.
func (e *UnitEconomics) Profit() Money { return e.profit }

// Margin returns profit as a percentage of the sale price.
func (e *UnitEconomics) Margin() float64 {
	return float64(e.profit.Kopecks()) * 100 / float64(e.price.Kopecks())
}
