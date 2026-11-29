package domain_test

import (
	"errors"
	"math"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestUnitEconomicsProfitAndMargin(t *testing.T) {
	t.Parallel()
	in := domain.UnitEconomicsInput{
		Price: money(t, "1000"), Cost: money(t, "400"),
		Logistics: money(t, "70"), LastMile: money(t, "20"),
		Storage: money(t, "10"), Returns: money(t, "30"),
		CommissionBP: 1500, AcquiringBP: 150, AdvertisingBP: 1000, TaxBP: 600,
	}
	economics, err := domain.NewUnitEconomics(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := economics.Profit().String(); got != "145.00" {
		t.Errorf("profit = %s, want 145.00", got)
	}
	if got := economics.Margin(); got != 14.5 {
		t.Errorf("margin = %g%%, want 14.5%%", got)
	}
}

func TestUnitEconomicsZeroCostAndLoss(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cost int64
		ads  int64
		want int64
	}{
		{name: "zero cost and fees", want: 1000},
		{name: "break even", cost: 1000},
		{name: "loss", cost: 1200, ads: 5000, want: -700},
	} {
		t.Run(tc.name, func(t *testing.T) {
			economics, err := domain.NewUnitEconomics(domain.UnitEconomicsInput{
				Price: domain.NewMoney(1000), Cost: domain.NewMoney(tc.cost), AdvertisingBP: tc.ads,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := economics.Profit().Kopecks(); got != tc.want {
				t.Errorf("profit = %d kopecks, want %d", got, tc.want)
			}
		})
	}
}

func TestUnitEconomicsRejectsInvalidValues(t *testing.T) {
	t.Parallel()
	price := domain.NewMoney(100)
	for _, tc := range []struct {
		name string
		in   domain.UnitEconomicsInput
	}{
		{name: "price is zero"},
		{name: "cost below zero", in: domain.UnitEconomicsInput{Price: price, Cost: domain.NewMoney(-1)}},
		{name: "returns below zero", in: domain.UnitEconomicsInput{Price: price, Returns: domain.NewMoney(-1)}},
		{name: "negative commission", in: domain.UnitEconomicsInput{Price: price, CommissionBP: -1}},
		{name: "tax above 100 percent", in: domain.UnitEconomicsInput{Price: price, TaxBP: 10001}},
		{name: "expense sum overflows", in: domain.UnitEconomicsInput{Price: price, Cost: domain.NewMoney(math.MaxInt64), Storage: price}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := domain.NewUnitEconomics(tc.in); !errors.Is(err, domain.ErrInvalidUnitEconomics) {
				t.Fatalf("got %v, want ErrInvalidUnitEconomics", err)
			}
		})
	}
}

func TestUnitEconomicsRoundsEachFeeToAKopeck(t *testing.T) {
	t.Parallel()
	economics, err := domain.NewUnitEconomics(domain.UnitEconomicsInput{
		Price: domain.NewMoney(5), CommissionBP: 1000, AcquiringBP: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := economics.Profit().Kopecks(); got != 3 {
		t.Errorf("profit = %d kopecks, want 3", got)
	}
}
