package domain

import "testing"

func TestCPCAdviceReserveAndObservedVolume(t *testing.T) {
	profit, err := CPCProfitability(CPCProfitInput{
		Spend: NewMoney(150_000), Sales: new(NewMoney(600_011)),
		SoldUnits: new(uint64(20)), CostPerUnit: new(NewMoney(20_000)),
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name                string
		profit              CPCProfitResult
		clicks              uint64
		current             *Money
		action              CPCBidAction
		limit, lower, upper int64
	}{
		{"lower", profit, 101, new(NewMoney(2000)), CPCBidLower, 1980, 1386, 1683},
		{"keep", profit, 101, new(NewMoney(1200)), CPCBidKeep, 1980, 1386, 1683},
		{"bounded upper is inclusive", profit, 101, new(NewMoney(1683)), CPCBidKeep, 1980, 1386, 1683},
		{"missing bid", profit, 101, nil, CPCBidMissingBid, 0, 0, 0},
		{"few clicks", profit, 99, new(NewMoney(1200)), CPCBidLowSample, 0, 0, 0},
		{"few units", CPCProfitResult{ContributionBeforeAds: profit.ContributionBeforeAds, Limited: true}, 101, new(NewMoney(1200)), CPCBidLowSample, 0, 0, 0},
		{"missing cost", CPCProfitResult{Missing: CPCMissingCost}, 101, new(NewMoney(1200)), CPCBidMissingEconomics, 0, 0, 0},
		{"negative margin", CPCProfitResult{ContributionBeforeAds: new(NewMoney(-200))}, 101, new(NewMoney(1200)), CPCBidNoMargin, 0, 0, 0},
		{"sub-kopek", CPCProfitResult{ContributionBeforeAds: new(NewMoney(100))}, 101, new(NewMoney(1200)), CPCBidNoMargin, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RecommendCPCBid(tt.profit, tt.clicks, tt.current)
			if got.Action != tt.action || got.BreakEven.Kopecks() != tt.limit ||
				got.Lower.Kopecks() != tt.lower || got.Upper.Kopecks() != tt.upper {
				t.Fatalf("action=%s, break-even=%s, lower=%s, upper=%s", got.Action, got.BreakEven, got.Lower, got.Upper)
			}
		})
	}
}
