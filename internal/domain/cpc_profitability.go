package domain

import (
	"cmp"
	"errors"
	"math/big"
)

// CPCProfitInput combines the attributed sales reported for one SKU. SoldUnits
// includes ModelSoldUnits when ModelAttributed is true. CostPerUnit prices
// direct units, and ModelCosts is the combined expense for all model units.
// Expenses exclude this campaign's ad spend. A nil value is a missing fact.
type CPCProfitInput struct {
	Spend           Money
	Sales           *Money
	SoldUnits       *uint64
	CostPerUnit     *Money
	ModelAttributed bool
	ModelSoldUnits  *uint64
	ModelCosts      *Money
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
	CPCMissingModelCost   CPCProfitMissing = "model_cost"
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
	if row.Spend.Kopecks() < 0 || negativeMoney(row.Sales) || negativeMoney(row.CostPerUnit) || negativeMoney(row.ModelCosts) {
		return errors.New("суммы отчета и затрат должны быть от нуля")
	}
	p.spend.Add(&p.spend, big.NewInt(row.Spend.Kopecks()))
	if row.Sales == nil {
		p.salesMissing = true
	} else {
		p.sales.Add(&p.sales, big.NewInt(row.Sales.Kopecks()))
	}
	directUnits, modelUnits, complete := cpcAttributedUnits(row)
	if !complete {
		p.missing = CPCMissingAttribution
		return nil
	}
	p.addExpenses(row, directUnits, modelUnits)
	return nil
}

func cpcAttributedUnits(row CPCProfitInput) (directUnits, modelUnits uint64, complete bool) {
	if row.Sales == nil || row.SoldUnits == nil || (row.Sales.IsZero() != (*row.SoldUnits == 0)) {
		return 0, 0, false
	}
	// Explicitly zero sales and units still give the observed ad loss.
	if !row.ModelAttributed {
		return *row.SoldUnits, 0, true
	}
	if row.ModelSoldUnits == nil || *row.ModelSoldUnits == 0 || *row.ModelSoldUnits > *row.SoldUnits {
		return 0, 0, false
	}
	return *row.SoldUnits - *row.ModelSoldUnits, *row.ModelSoldUnits, true
}

func (p *cpcProfitTotals) addExpenses(row CPCProfitInput, directUnits, modelUnits uint64) {
	if directUnits > 0 && row.CostPerUnit == nil {
		p.missing = cmp.Or(p.missing, CPCMissingCost)
		return
	}
	if modelUnits > 0 && row.ModelCosts == nil {
		p.missing = cmp.Or(p.missing, CPCMissingModelCost)
		return
	}
	p.units.Add(&p.units, new(big.Int).SetUint64(directUnits+modelUnits))
	if directUnits > 0 {
		units := new(big.Int).SetUint64(directUnits)
		p.expenses.Add(&p.expenses, units.Mul(units, big.NewInt(row.CostPerUnit.Kopecks())))
	}
	if modelUnits > 0 {
		p.expenses.Add(&p.expenses, big.NewInt(row.ModelCosts.Kopecks()))
	}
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
