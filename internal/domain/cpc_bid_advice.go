package domain

// CPCBidAction describes the next review step or reason for withholding advice.
type CPCBidAction string

// CPCBidLower and the other actions label the available scenario or its limitation.
const (
	CPCBidLower            CPCBidAction = "lower"
	CPCBidKeep             CPCBidAction = "keep"
	CPCBidMissingBid       CPCBidAction = "missing_bid"
	CPCBidMissingEconomics CPCBidAction = "missing_economics"
	CPCBidLowSample        CPCBidAction = "low_sample"
	CPCBidNoMargin         CPCBidAction = "no_margin"
)

// CPCBidMinClicks and the remaining constants document the conservative scenario policy.
const (
	CPCBidMinClicks = 100
	CPCBidMinUnits  = cpcSmallSampleUnits
	CPCBidLowerPct  = 70
	CPCBidUpperPct  = 85
)

// CPCBidAdvice is a fixed-volume CPC estimate in kopecks per click.
// BreakEven, Lower and Upper are meaningful only for CPCBidKeep or CPCBidLower.
type CPCBidAdvice struct {
	Action    CPCBidAction
	BreakEven Money
	Lower     Money
	Upper     Money
}

// RecommendCPCBid assumes the observed volume and contribution stay fixed.
// The 100-click and 10-unit evidence gate and 70–85% range are conservative UI
// policies. They are neither statistical confidence bounds nor auction limits.
func RecommendCPCBid(profit CPCProfitResult, clicks uint64, current *Money) CPCBidAdvice {
	switch {
	case profit.ContributionBeforeAds == nil:
		return CPCBidAdvice{Action: CPCBidMissingEconomics}
	case clicks < CPCBidMinClicks || profit.Limited:
		return CPCBidAdvice{Action: CPCBidLowSample}
	case current == nil || negativeMoney(current):
		return CPCBidAdvice{Action: CPCBidMissingBid}
	case profit.ContributionBeforeAds.Kopecks() <= 0:
		return CPCBidAdvice{Action: CPCBidNoMargin}
	}

	// The evidence gate bounds breakEven to MaxInt64/100. Applying a percentage
	// therefore fits in int64, including at the largest representable input.
	breakEven := int64(uint64(profit.ContributionBeforeAds.Kopecks()) / clicks)
	lower, upper := breakEven*CPCBidLowerPct/100, breakEven*CPCBidUpperPct/100
	if lower == 0 {
		return CPCBidAdvice{Action: CPCBidNoMargin}
	}
	action := CPCBidKeep
	if current.Kopecks() > upper {
		action = CPCBidLower
	}
	return CPCBidAdvice{
		Action: action, BreakEven: NewMoney(breakEven), Lower: NewMoney(lower), Upper: NewMoney(upper),
	}
}
