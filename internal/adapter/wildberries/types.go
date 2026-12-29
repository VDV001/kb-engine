// Package wildberries reads WB order snapshots and financial report details.
package wildberries

import (
	"encoding/json/v2"
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Amount preserves the signed decimal reported by WB. MinorUnits is usable only
// when MinorUnitsKnown is true (one hundredth of the currency unit). A nil
// *Amount means WB omitted the amount or returned null. Some financial fields
// contain fractions of a hundredth, so Decimal is retained exactly.
type Amount struct {
	Decimal         string
	MinorUnits      int64
	MinorUnitsKnown bool
}

var decimalPattern = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?(?:[eE]([+-]?[0-9]+))?$`)

// UnmarshalJSON decodes a decimal number or a quoted decimal, preserving its precision.
func (a *Amount) UnmarshalJSON(data []byte) error {
	raw := string(data)
	if strings.HasPrefix(raw, `"`) {
		if err := json.Unmarshal(data, &raw); err != nil {
			return ErrMalformed
		}
	}
	matches := decimalPattern.FindStringSubmatch(raw)
	if len(raw) > 128 || matches == nil {
		return ErrMalformed
	}
	if matches[1] != "" {
		exponent, err := strconv.Atoi(matches[1])
		if err != nil || exponent < -128 || exponent > 128 {
			return ErrMalformed
		}
	}
	value, ok := new(big.Rat).SetString(raw)
	if !ok {
		return ErrMalformed
	}
	value.Mul(value, big.NewRat(100, 1))
	*a = Amount{Decimal: raw}
	if value.IsInt() {
		if !value.Num().IsInt64() {
			return ErrMalformed
		}
		a.MinorUnits, a.MinorUnitsKnown = value.Num().Int64(), true
	}
	return nil
}

// Errors returned when a Wildberries request or report cannot be completed.
var (
	ErrMalformed    = errors.New("wildberries: malformed response")
	ErrUnauthorized = errors.New("wildberries: authorization rejected")
	ErrRateLimited  = errors.New("wildberries: rate limit exceeded")
	ErrRedirect     = errors.New("wildberries: redirect rejected")
	ErrEndpoint     = errors.New("wildberries: invalid endpoint")
	ErrPeriod       = errors.New("wildberries: invalid period")
	ErrTransport    = errors.New("wildberries: transport failure")
	ErrTooManyPages = errors.New("wildberries: page limit exceeded")
)

// ErrOrderFeedBase marks a base token whose rate limit prevents a complete order snapshot.
var ErrOrderFeedBase = errors.New("wildberries: base token cannot load the complete order feed")

// OrderReport is a coherent order-feed snapshot. Currency applies to every row.
type OrderReport struct {
	SnapshotTime string
	Currency     string
	Rows         []OrderRow
}

// OrderRow represents a single assembly order (one item). Unknown future status
// values are preserved verbatim. Optional fields use nil for missing/null.
type OrderRow struct {
	NmID                int64     `json:"nmId"`
	ChrtID              *int64    `json:"chrtId"`
	SRID                string    `json:"srid"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
	Status              string    `json:"status"`
	CancelType          *string   `json:"cancelType"`
	WarehouseName       *string   `json:"warehouseName"`
	WarehouseRegion     *string   `json:"warehouseRegion"`
	DestinationCity     *string   `json:"destinationCity"`
	DestinationDistrict *string   `json:"destinationDistrict"`
	IsMP                *bool     `json:"isMp"`
	IsB2B               *bool     `json:"isB2b"`
	SellerPrice         *Amount   `json:"sellerPrice"`
}

// FinanceReport contains one report periodicity. NoData means the initial
// request returned HTTP 204. A nonempty successful report also ends with 204.
type FinanceReport struct {
	Period string
	NoData bool
	Rows   []FinanceRow
}

// FinanceRow preserves the operation, currency and reported amounts separately.
// Amounts retain WB's original signs and must be interpreted using operation
// semantics before they can be aggregated. Date strings retain WB's precision.
type FinanceRow struct {
	RRDID                        int64   `json:"rrdId"`
	ReportID                     *int64  `json:"reportId"`
	ReportType                   *int64  `json:"reportType"`
	Currency                     *string `json:"currency"`
	SRID                         *string `json:"srid"`
	OrderID                      *int64  `json:"orderId"`
	OrderUID                     *string `json:"orderUid"`
	NmID                         *int64  `json:"nmId"`
	VendorCode                   *string `json:"vendorCode"`
	SKU                          *string `json:"sku"`
	Quantity                     *int64  `json:"quantity"`
	DocTypeName                  *string `json:"docTypeName"`
	SellerOperName               *string `json:"sellerOperName"`
	BonusTypeName                *string `json:"bonusTypeName"`
	DateFrom                     *string `json:"dateFrom"`
	DateTo                       *string `json:"dateTo"`
	CreateDate                   *string `json:"createDate"`
	OrderDt                      *string `json:"orderDt"`
	SaleDt                       *string `json:"saleDt"`
	RRDate                       *string `json:"rrDate"`
	IsB2B                        *bool   `json:"isB2b"`
	RetailPrice                  *Amount `json:"retailPrice"`
	RetailAmount                 *Amount `json:"retailAmount"`
	RetailPriceWithDisc          *Amount `json:"retailPriceWithDisc"`
	PPVZSalesCommission          *Amount `json:"ppvzSalesCommission"`
	ForPay                       *Amount `json:"forPay"`
	PPVZReward                   *Amount `json:"ppvzReward"`
	AcquiringFee                 *Amount `json:"acquiringFee"`
	VW                           *Amount `json:"vw"`
	VWNDS                        *Amount `json:"vwNds"`
	DeliveryAmount               *int64  `json:"deliveryAmount"`
	ReturnAmount                 *int64  `json:"returnAmount"`
	DeliveryService              *Amount `json:"deliveryService"`
	Penalty                      *Amount `json:"penalty"`
	AdditionalPayment            *Amount `json:"additionalPayment"`
	RebillLogisticCost           *Amount `json:"rebillLogisticCost"`
	PaidStorage                  *Amount `json:"paidStorage"`
	Deduction                    *Amount `json:"deduction"`
	PaidAcceptance               *Amount `json:"paidAcceptance"`
	InstallmentCofinancingAmount *Amount `json:"installmentCofinancingAmount"`
	CashbackAmount               *Amount `json:"cashbackAmount"`
	CashbackDiscount             *Amount `json:"cashbackDiscount"`
	CashbackCommissionChange     *Amount `json:"cashbackCommissionChange"`
	PaymentSchedule              *Amount `json:"paymentSchedule"`
}

// FinanceControlReport contains independent totals from the report list.
// Period is the requested reporting frequency; NoData denotes initial HTTP 204.
type FinanceControlReport struct {
	Period string
	NoData bool
	Rows   []FinanceControlRow
}

// FinanceControlRow contains the report identity, dates and exact control totals.
// Nil monetary fields denote missing or null values rather than zero.
type FinanceControlRow struct {
	ReportID                    int64   `json:"reportId"`
	ReportType                  int64   `json:"reportType"`
	Currency                    string  `json:"currency"`
	DateFrom                    string  `json:"dateFrom"`
	DateTo                      string  `json:"dateTo"`
	CreateDate                  string  `json:"createDate"`
	RetailAmountSum             *Amount `json:"retailAmountSum"`
	ForPaySum                   *Amount `json:"forPaySum"`
	DeliveryServiceSum          *Amount `json:"deliveryServiceSum"`
	PaidStorageSum              *Amount `json:"paidStorageSum"`
	PaidAcceptanceSum           *Amount `json:"paidAcceptanceSum"`
	DeductionSum                *Amount `json:"deductionSum"`
	PenaltySum                  *Amount `json:"penaltySum"`
	AdditionalPaymentSum        *Amount `json:"additionalPaymentSum"`
	CashbackAmountSum           *Amount `json:"cashbackAmountSum"`
	CashbackDiscountSum         *Amount `json:"cashbackDiscountSum"`
	CashbackCommissionChangeSum *Amount `json:"cashbackCommissionChangeSum"`
	PaymentSchedule             *Amount `json:"paymentSchedule"`
	BankPaymentSum              *Amount `json:"bankPaymentSum"`
}
