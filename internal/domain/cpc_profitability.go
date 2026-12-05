package domain

import (
	"errors"
	"math/big"
)

// CPCProfitInput combines attributed report values and the complete per-unit
// expenses other than the campaign spend. A nil value denotes a missing fact.
type CPCProfitInput struct {
	Spend       Money
	Sales       *Money
	SoldUnits   *uint64
	CostPerUnit *Money
}

// CPCProfitOutcome describes the result of subtracting campaign spend.
type CPCProfitOutcome string

// CPCRecoups and the other outcomes describe whether the available facts cover spend.
const (
	CPCRecoups      CPCProfitOutcome = "recoups"
	CPCAtLoss       CPCProfitOutcome = "loss"
	CPCInsufficient CPCProfitOutcome = "insufficient"
)

// CPCProfitMissing identifies why the estimate cannot be presented.
type CPCProfitMissing string

// CPCMissingAttribution and the other reasons explain an incomplete estimate.
const (
	CPCMissingAttribution CPCProfitMissing = "attribution"
	CPCMissingCost        CPCProfitMissing = "cost"
	CPCNoActivity         CPCProfitMissing = "no_activity"
)

// CPCProfitResult contains the observed amounts and contribution under the entered costs.
type CPCProfitResult struct {
	Outcome               CPCProfitOutcome
	Missing               CPCProfitMissing
	Spend                 Money
	Sales                 *Money
	DRR                   *float64
	ContributionBeforeAds *Money
	ProfitAfterAds        *Money
	Limited               bool
}

var errCPCProfitRange = errors.New("сумма расчета выходит за допустимый диапазон")

const cpcSmallSampleUnits = 10

// CPCProfitability estimates the contribution recorded for one or more report
// rows from the same campaign and period, under the supplied cost assumptions.
func CPCProfitability(rows ...CPCProfitInput) (CPCProfitResult, error) {
	var p cpcProfitTotals
	for _, row := range rows {
		if err := p.add(row); err != nil {
			return CPCProfitResult{}, err
		}
	}
	return p.result(len(rows) == 0)
}

type cpcProfitTotals struct {
	spend, sales, expenses, units big.Int
	salesMissing                  bool
	missing                       CPCProfitMissing
}

func (p *cpcProfitTotals) add(row CPCProfitInput) error {
	if row.Spend.Kopecks() < 0 || negativeMoney(row.Sales) || negativeMoney(row.CostPerUnit) {
		return errors.New("суммы отчета и затрат должны быть от нуля")
	}
	p.spend.Add(&p.spend, big.NewInt(row.Spend.Kopecks()))
	if row.Sales == nil {
		p.salesMissing = true
	} else {
		p.sales.Add(&p.sales, big.NewInt(row.Sales.Kopecks()))
	}
	switch {
	case row.Sales == nil || row.SoldUnits == nil || (row.Sales.IsZero() != (*row.SoldUnits == 0)):
		p.missing = CPCMissingAttribution
	case *row.SoldUnits == 0:
		// Explicitly zero sales and units still give the observed ad loss.
	case row.CostPerUnit == nil:
		if p.missing == "" {
			p.missing = CPCMissingCost
		}
	default:
		units := new(big.Int).SetUint64(*row.SoldUnits)
		p.units.Add(&p.units, units)
		p.expenses.Add(&p.expenses, units.Mul(units, big.NewInt(row.CostPerUnit.Kopecks())))
	}
	return nil
}

func negativeMoney(value *Money) bool { return value != nil && value.Kopecks() < 0 }

func (p *cpcProfitTotals) result(empty bool) (CPCProfitResult, error) {
	if !p.spend.IsInt64() || !p.sales.IsInt64() {
		return CPCProfitResult{}, errCPCProfitRange
	}
	result := CPCProfitResult{Outcome: CPCInsufficient, Missing: p.missing, Spend: NewMoney(p.spend.Int64())}
	if empty {
		result.Missing = CPCMissingAttribution
		return result, nil
	}
	if !p.salesMissing {
		result.Sales = new(NewMoney(p.sales.Int64()))
		result.DRR = CPCShare(float64(p.spend.Int64()), float64(p.sales.Int64()))
	}
	if p.missing != "" {
		return result, nil
	}
	if p.spend.Sign() == 0 && p.sales.Sign() == 0 {
		result.Missing = CPCNoActivity
		return result, nil
	}
	contribution := new(big.Int).Sub(&p.sales, &p.expenses)
	profit := new(big.Int).Sub(contribution, &p.spend)
	if !contribution.IsInt64() || !profit.IsInt64() {
		return CPCProfitResult{}, errCPCProfitRange
	}
	result.ContributionBeforeAds = new(NewMoney(contribution.Int64()))
	result.ProfitAfterAds = new(NewMoney(profit.Int64()))
	result.Outcome = CPCRecoups
	if profit.Sign() < 0 {
		result.Outcome = CPCAtLoss
	}
	// ponytail: under ten attributed sales is a UI caution, not a statistical
	// confidence interval. Any recommendation needs an independently validated threshold.
	result.Limited = p.units.Cmp(big.NewInt(cpcSmallSampleUnits)) < 0
	return result, nil
}
