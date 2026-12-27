package usage

import (
	"math/big"

	"github.com/daniil/kb-engine/internal/domain"
)

// CostSource identifies the basis of the expense for one call.
type CostSource string

// Cost sources distinguish confirmed expenses from estimates and missing data.
const (
	CostActual  CostSource = "actual"
	CostOwn     CostSource = "own"
	CostCatalog CostSource = "catalog"
	CostUnknown CostSource = "unknown"
)

// CallCost is one call's expense in picodollars. Source distinguishes zero from unknown.
type CallCost struct {
	Pico   int64
	Source CostSource
}

// PriceBook supplies the reporting ID and estimates under the applicable rates.
type PriceBook interface {
	ReportingModel(c domain.ModelCall) string
	Estimate(c domain.ModelCall) CallCost
}

// PriceCall uses a confirmed price first, including an explicit zero or a failed call.
func PriceCall(c domain.ModelCall, prices PriceBook) CallCost {
	if c.Billed() {
		return CallCost{Pico: c.Cost(), Source: CostActual}
	}
	if c.Counted() && prices != nil {
		return prices.Estimate(c)
	}
	return CallCost{Source: CostUnknown}
}

// SpendBreakdown keeps exact sums and call counts for each kind of expense.
type SpendBreakdown struct {
	actual, estimated                         big.Int
	ActualCalls, EstimatedCalls, UnknownCalls int
}

func (s *SpendBreakdown) add(cost CallCost) {
	switch cost.Source {
	case CostActual:
		s.ActualCalls++
		s.actual.Add(&s.actual, big.NewInt(cost.Pico))
	case CostOwn, CostCatalog:
		s.EstimatedCalls++
		s.estimated.Add(&s.estimated, big.NewInt(cost.Pico))
	default:
		s.UnknownCalls++
	}
}

// PicoStrings returns exact decimal integers for the frontend.
func (s SpendBreakdown) PicoStrings() (actual, estimated string) {
	return s.actual.String(), s.estimated.String()
}

// TotalPico returns a copy of the combined expense.
func (s SpendBreakdown) TotalPico() *big.Int {
	return new(big.Int).Add(&s.actual, &s.estimated)
}
