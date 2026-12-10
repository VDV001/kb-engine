package domain

import (
	"strconv"
	"strings"
)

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
	Current   string
	BreakEven Money
	Lower     Money
	Upper     Money
}

// RecommendCPCBid assumes the observed volume and contribution stay fixed.
// The 100-click and 10-unit evidence gate and 70–85% range are conservative UI
// policies. They are neither statistical confidence bounds nor auction limits.
func RecommendCPCBid(profit CPCProfitResult, clicks uint64, current string) CPCBidAdvice {
	quote, subKopeck, hasQuote := parseCPCBidQuote(current)
	var advice CPCBidAdvice
	if hasQuote {
		advice.Current = quote.String() + subKopeck
	}
	switch {
	case profit.ContributionBeforeAds == nil:
		advice.Action = CPCBidMissingEconomics
	case clicks < CPCBidMinClicks || profit.Limited:
		advice.Action = CPCBidLowSample
	case !hasQuote:
		advice.Action = CPCBidMissingBid
	case profit.ContributionBeforeAds.Kopecks() <= 0:
		advice.Action = CPCBidNoMargin
	default:
		// The evidence gate bounds breakEven to MaxInt64/100. Applying a
		// percentage therefore fits in int64 for every representable input.
		breakEven := int64(uint64(profit.ContributionBeforeAds.Kopecks()) / clicks)
		lower, upper := breakEven*CPCBidLowerPct/100, breakEven*CPCBidUpperPct/100
		if lower == 0 {
			advice.Action = CPCBidNoMargin
			return advice
		}
		advice.Action = CPCBidKeep
		if quote.Kopecks() > upper || (quote.Kopecks() == upper && subKopeck != "") {
			advice.Action = CPCBidLower
		}
		advice.BreakEven, advice.Lower, advice.Upper = NewMoney(breakEven), NewMoney(lower), NewMoney(upper)
	}
	return advice
}

// Ozon sends quoted bids in millionths of a ruble. The recommendation remains
// in whole kopecks, but an exact quote above its upper bound must stay above.
func parseCPCBidQuote(raw string) (Money, string, bool) {
	clean := trimRubleWord(moneyCleaner.Replace(strings.TrimSpace(raw)))
	clean = strings.ReplaceAll(clean, ",", ".")
	if strings.HasPrefix(clean, "-") {
		return Money{}, "", false
	}
	whole, fraction, _ := strings.Cut(clean, ".")
	var subKopeck string
	if len(fraction) > 2 {
		if len(fraction) > 6 {
			return Money{}, "", false
		}
		if _, err := strconv.ParseUint(fraction[2:], 10, 16); err != nil {
			return Money{}, "", false
		}
		subKopeck = strings.TrimRight(fraction[2:], "0")
		clean = whole + "." + fraction[:2]
	}
	quote, err := ParseMoney(clean)
	return quote, subKopeck, err == nil
}
