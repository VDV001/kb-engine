package domain

import (
	"math"
	"testing"
)

func TestCPCProfitabilityUsesAttributedUnits(t *testing.T) {
	for _, tt := range []struct {
		name                    string
		cost, contribution, net int64
		outcome                 CPCProfitOutcome
	}{
		{"profit", 10_000, 20_000, 14_000, CPCRecoups},
		{"loss", 20_000, -10_000, -16_000, CPCAtLoss},
		{"breakeven", 15_000, 5_000, 0, CPCRecoups},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spend := int64(6_000)
			if tt.name == "breakeven" {
				spend = 5_000
			}
			got, err := CPCProfitability(CPCProfitInput{
				Spend: NewMoney(spend), Sales: new(NewMoney(50_000)), SoldUnits: new(uint64(3)), CostPerUnit: new(NewMoney(tt.cost)),
			})
			if err != nil || got.Outcome != tt.outcome || got.ProfitAfterAds == nil || got.ProfitAfterAds.Kopecks() != tt.net ||
				got.ContributionBeforeAds == nil || got.ContributionBeforeAds.Kopecks() != tt.contribution || !got.Limited {
				t.Fatalf("result = %+v, error = %v", got, err)
			}
		})
	}
}

func TestCPCProfitabilityDistinguishesZeroAndMissing(t *testing.T) {
	confirmedZero := CPCProfitInput{Spend: NewMoney(625), Sales: new(NewMoney(0)), SoldUnits: new(uint64(0))}
	got, err := CPCProfitability(confirmedZero)
	if err != nil || got.Outcome != CPCAtLoss || got.DRR != nil || got.ProfitAfterAds == nil || got.ProfitAfterAds.Kopecks() != -625 {
		t.Fatalf("zero sales = %+v, %v", got, err)
	}
	for _, tt := range []struct {
		input CPCProfitInput
		want  CPCProfitMissing
	}{
		{CPCProfitInput{Spend: NewMoney(100)}, CPCMissingAttribution},
		{CPCProfitInput{Spend: NewMoney(100), Sales: new(NewMoney(100)), SoldUnits: new(uint64(1))}, CPCMissingCost},
		{CPCProfitInput{Spend: NewMoney(100), Sales: new(NewMoney(100)), SoldUnits: new(uint64(0))}, CPCMissingAttribution},
	} {
		got, err := CPCProfitability(tt.input)
		if err != nil || got.Outcome != CPCInsufficient || got.Missing != tt.want || got.ProfitAfterAds != nil {
			t.Fatalf("incomplete result = %+v, %v", got, err)
		}
	}
}

func TestCPCProfitabilityNoActivityMakesNoClaim(t *testing.T) {
	got, err := CPCProfitability(CPCProfitInput{Sales: new(NewMoney(0)), SoldUnits: new(uint64(0))})
	if err != nil || got.Outcome != CPCInsufficient || got.Missing != CPCNoActivity || got.ProfitAfterAds != nil {
		t.Fatalf("no activity = %+v, %v", got, err)
	}
}

func TestCPCProfitabilityCampaignRequiresAllRows(t *testing.T) {
	visible := CPCProfitInput{Spend: NewMoney(200), Sales: new(NewMoney(2_000)), SoldUnits: new(uint64(10)), CostPerUnit: new(NewMoney(10))}
	hidden := CPCProfitInput{Spend: NewMoney(800), Sales: new(NewMoney(1_000)), SoldUnits: new(uint64(5))}
	got, err := CPCProfitability(visible, hidden)
	if err != nil || got.Outcome != CPCInsufficient || got.Spend.Kopecks() != 1_000 ||
		got.Sales == nil || got.Sales.Kopecks() != 3_000 || got.DRR == nil || got.ProfitAfterAds != nil {
		t.Fatalf("incomplete campaign = %+v, %v", got, err)
	}
	hidden.CostPerUnit = new(NewMoney(40))
	got, err = CPCProfitability(visible, hidden)
	if err != nil || got.Outcome != CPCRecoups || got.Limited || got.ProfitAfterAds == nil || got.ProfitAfterAds.Kopecks() != 1_700 {
		t.Fatalf("complete campaign = %+v, %v", got, err)
	}
}

func TestCPCProfitabilityRejectsOverflow(t *testing.T) {
	_, err := CPCProfitability(CPCProfitInput{Spend: NewMoney(math.MaxInt64), Sales: new(NewMoney(1)), SoldUnits: new(uint64(math.MaxUint64)), CostPerUnit: new(NewMoney(3))})
	if err == nil {
		t.Fatal("expected an overflow error")
	}
}
