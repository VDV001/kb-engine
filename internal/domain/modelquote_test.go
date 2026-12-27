package domain_test

import (
	"math"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func checkQuote(t *testing.T, got domain.CostQuote, input, output, total *int64) {
	t.Helper()
	for _, part := range []struct {
		name      string
		got, want *int64
	}{
		{"input", got.Input, input},
		{"output", got.Output, output},
		{"total", got.Total, total},
	} {
		if part.want == nil {
			if part.got != nil {
				t.Errorf("%s = %d, want unknown", part.name, *part.got)
			}
		} else if part.got == nil {
			t.Errorf("%s unknown, want %d", part.name, *part.want)
		} else if *part.got != *part.want {
			t.Errorf("%s = %d, want %d", part.name, *part.got, *part.want)
		}
	}
}

func TestModelPriceQuote(t *testing.T) {
	price, err := domain.ParseModelPricePerMillion("0.07", "0.35")
	if err != nil {
		t.Fatal(err)
	}
	half := new(int64(700_000_000))
	checkQuote(t, price.Quote(10_000, new(2_000)), half, half, new(int64(1_400_000_000)))
	checkQuote(t, price.Quote(10_000, nil), half, nil, nil)
	checkQuote(t, price.Quote(-1, new(2_000)), nil, half, nil)
	zero := new(int64(0))
	checkQuote(t, price.Quote(0, new(0)), zero, zero, zero)
	checkQuote(t, domain.ModelPrice{}.Quote(10, new(3)), zero, zero, zero)
}

func TestModelTariffQuoteFullPrompt(t *testing.T) {
	tariff := domain.ModelTariff{
		Input:      []domain.TokenTier{{Max: 10, Pico: 10}, {Min: 10, Pico: 20}},
		Output:     []domain.TokenTier{{Max: 10, Pico: 30}, {Min: 10, Pico: 40}},
		CacheRead:  []domain.TokenTier{{Max: 10, Pico: 1}, {Min: 10, Pico: 2}},
		CacheWrite: []domain.TokenTier{{Max: 10, Pico: 12}, {Min: 10, Pico: 24}},
	}
	quote := func(in int) domain.CostQuote {
		return tariff.Quote(in, new(4), new(3), new(2))
	}
	checkQuote(t, quote(9), new(int64(67)), new(int64(120)), new(int64(187)))
	checkQuote(t, quote(10), new(int64(154)), new(int64(160)), new(int64(314)))
	checkQuote(t, tariff.Quote(10, nil, new(0), new(0)), new(int64(200)), nil, nil)
	checkQuote(t, tariff.Quote(0, new(0), nil, nil), nil, new(int64(0)), nil)
	for _, counts := range [][2]*int{{nil, new(0)}, {new(0), nil}, {new(8), new(3)}, {new(-1), new(0)}} {
		checkQuote(t, tariff.Quote(10, new(4), counts[0], counts[1]), nil, new(int64(160)), nil)
	}
}

func TestModelTariffQuoteMissingRates(t *testing.T) {
	zero := new(int64(0))
	tariff := domain.ModelTariff{Input: []domain.TokenTier{{Pico: 0}}}
	checkQuote(t, tariff.Quote(1, new(0), nil, nil), zero, nil, nil)
	tariff.Output = []domain.TokenTier{{Min: 2, Pico: 3}}
	checkQuote(t, tariff.Quote(1, new(0), nil, nil), zero, nil, nil)
	tariff.Output = []domain.TokenTier{{Pico: 3}}
	checkQuote(t, tariff.Quote(1, new(2), new(1), nil), nil, new(int64(6)), nil)
	checkQuote(t, tariff.Quote(1, new(0), new(0), nil), zero, zero, zero)
	tariff.Input = nil
	checkQuote(t, tariff.Quote(0, new(0), nil, nil), nil, zero, nil)
}

func TestQuoteOverflow(t *testing.T) {
	price, err := domain.ParseModelPricePerToken("1000000", "1")
	if err != nil {
		t.Fatal(err)
	}
	checkQuote(t, price.Quote(10, new(1)), nil, new(int64(1_000_000_000_000)), nil)
	checkQuote(t, price.Quote(9, new(1_000_000)), new(int64(9e18)), new(int64(1e18)), nil)
	tariff := domain.ModelTariff{
		Input:  []domain.TokenTier{{Pico: 1}},
		Output: []domain.TokenTier{{Pico: math.MaxInt64}},
	}
	one := new(int64(1))
	checkQuote(t, tariff.Quote(1, new(1), nil, nil), one, new(int64(math.MaxInt64)), nil)
	checkQuote(t, tariff.Quote(1, new(2), nil, nil), one, nil, nil)
}
