package domain_test

import (
	"math"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestTariffAccounting(t *testing.T) {
	tariff := domain.ModelTariff{
		Input:      []domain.TokenTier{{Pico: 10}},
		Output:     []domain.TokenTier{{Pico: 30}},
		CacheRead:  []domain.TokenTier{{Pico: 1}},
		CacheWrite: []domain.TokenTier{{Pico: 12}},
	}
	for _, tc := range []struct {
		name                   string
		read, write, reasoning *int
		want                   int64
		ok                     bool
	}{
		{"breakdown included in totals", new(3), new(2), new(4), 5*10 + 3 + 2*12 + 4*30, true},
		{"explicit zero", new(0), new(0), nil, 220, true},
		{"missing read", nil, new(0), nil, 0, false},
		{"missing write", new(0), nil, nil, 0, false},
		{"excess cache", new(8), new(3), nil, 0, false},
		{"overflowing counters", new(1), new(math.MaxInt), nil, 0, false},
		{"excess reasoning", new(0), new(0), new(5), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := domain.NewModelCall(time.Now(), domain.CallAnswer, "test", 10, 4, true, 0, 0, false)
			if err != nil {
				t.Fatal(err)
			}
			c = c.WithDetails(domain.CallDetails{CacheRead: tc.read, CacheWrite: tc.write, Reasoning: tc.reasoning})
			if got, ok := tariff.Estimate(c); got != tc.want || ok != tc.ok {
				t.Fatalf("Estimate = %d, %t, want %d, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTariffZeroAndOverflow(t *testing.T) {
	tariff := domain.ModelTariff{
		Input:  []domain.TokenTier{{Pico: math.MaxInt64}},
		Output: []domain.TokenTier{{Pico: 1}},
	}
	for _, tc := range []struct {
		in, out int
		counted bool
		want    int64
		ok      bool
	}{
		{0, 0, false, 0, false},
		{0, 0, true, 0, true},
		{1, 0, true, math.MaxInt64, true},
		{1, 1, true, 0, false},
		{2, 0, true, 0, false},
	} {
		c, err := domain.NewModelCall(time.Now(), domain.CallAnswer, "test", tc.in, tc.out, tc.counted, 0, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := tariff.Estimate(c); ok != tc.ok || got != tc.want {
			t.Errorf("%+v: got %d, %t", tc, got, ok)
		}
	}
}
