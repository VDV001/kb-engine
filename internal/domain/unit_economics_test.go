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

func TestUnitEconomicsROIUsesCostPrice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cost int64
		rate int64
		want float64
		ok   bool
	}{
		{"positive", 60, 1500, 100 * 25.0 / 60, true},
		{"loss", 120, 0, 100 * -20.0 / 120, true},
		{"zero cost", 0, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := domain.NewUnitEconomics(domain.UnitEconomicsInput{
				Price: domain.NewMoney(100), Cost: domain.NewMoney(tc.cost), CommissionBP: tc.rate,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := result.ROI(); got != tc.want || ok != tc.ok {
				t.Fatalf("ROI = %g, %v, want %g, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestUnitEconomicsBreakEvenPriceUsesRoundedFees(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		fixed      int64
		commission int64
		acquiring  int64
		want       int64
		wantErr    error
	}{
		{name: "no expenses", want: 1},
		{name: "one rounded fee", fixed: 3, commission: 2500, want: 4},
		{name: "early break-even followed by a loss", fixed: 1, commission: 4000, acquiring: 4000, want: 5},
		{name: "next rounding period", fixed: 2001, commission: 4000, acquiring: 4000, want: 10005},
		{name: "no positive contribution", fixed: 1, commission: 10000, wantErr: domain.ErrUnitBreakEvenRates},
		{name: "fees exceed price", fixed: 1, commission: 7000, acquiring: 5000, wantErr: domain.ErrUnitBreakEvenRates},
		{name: "last supported price", fixed: math.MaxInt64, want: math.MaxInt64},
		{name: "outside Money", fixed: math.MaxInt64, commission: 1, wantErr: domain.ErrUnitBreakEvenRange},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := domain.UnitEconomicsInput{
				Price: domain.NewMoney(1), Cost: domain.NewMoney(tc.fixed),
				CommissionBP: tc.commission, AcquiringBP: tc.acquiring,
			}
			result, err := domain.NewUnitEconomics(in)
			if err != nil {
				t.Fatal(err)
			}
			got, err := result.BreakEvenPrice()
			if got.Kopecks() != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("price = %v, %v, want %d kopecks, %v", got, err, tc.want, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if tc.want > 1 {
				in.Price = domain.NewMoney(tc.want - 1)
				below, err := domain.NewUnitEconomics(in)
				if err != nil || below.Profit().Kopecks() >= 0 {
					t.Fatalf("price just below the threshold must make a loss, got %v, %v", below, err)
				}
			}
			for offset := range min(int64(10_000), math.MaxInt64-tc.want+1) {
				in.Price = domain.NewMoney(tc.want + offset)
				sale, err := domain.NewUnitEconomics(in)
				if err != nil || sale.Profit().Kopecks() < 0 {
					t.Fatalf("price %s at or above the threshold made a loss, got %v, %v", in.Price, sale, err)
				}
			}
		})
	}
}
