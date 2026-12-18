package marketledger

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// ErrWBReconciliation indicates that a statement cannot be verified.
var ErrWBReconciliation = errors.New("финансовый отчет Wildberries не прошел сверку")

// WBFinanceInput preserves the provider's raw decimal fields and operation identity.
// The journal does not infer a warehouse movement or purchase cost from a financial row.
type WBFinanceInput struct {
	ReportID, RowID, SKU, Article, SRID, DocType, Kind string
	OrderDate, SaleDate, AccrualDate                   string
	Quantity                                           int64
	Fields                                             map[string]string
}

// WBFinanceRow contains the calculated values and original financial input.
type WBFinanceRow struct {
	ID          string         `json:"id"`
	SKU         string         `json:"sku"`
	Kind        string         `json:"kind"`
	Amount      string         `json:"amount"`
	Commission  string         `json:"commission"`
	Logistics   string         `json:"logistics"`
	ForPay      string         `json:"forPay"`
	Other       string         `json:"other"`
	BankPayment string         `json:"bankPayment"`
	Input       WBFinanceInput `json:"input"`
}

// WBFinanceTotals contains the displayed financial aggregates.
type WBFinanceTotals struct {
	Revenue     string `json:"revenue"`
	Commission  string `json:"commission"`
	Logistics   string `json:"logistics"`
	ForPay      string `json:"forPay"`
	Other       string `json:"other"`
	BankPayment string `json:"bankPayment"`
}

// WBProductTotals groups financial operations by marketplace SKU.
type WBProductTotals struct {
	SKU      string `json:"sku"`
	NetUnits int64  `json:"netUnits"`
	PerUnit  string `json:"perUnit,omitempty"`
	WBFinanceTotals
}

// WBFinanceControl is the independent summary from sales-reports/list.
type WBFinanceControl struct {
	ReportID    string
	ForPay      string
	BankPayment string
	Revenue     string
}

// WBFinanceChange records an added, revised or removed financial row.
type WBFinanceChange struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Previous string `json:"previous,omitempty"`
	Current  string `json:"current,omitempty"`
	At       string `json:"at"`
}

// WBStatement is a reconciled snapshot for a cabinet and date range.
type WBStatement struct {
	Account   string            `json:"account"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	CheckedAt string            `json:"checkedAt"`
	Confirmed bool              `json:"confirmed"`
	Rows      []WBFinanceRow    `json:"rows"`
	Products  []WBProductTotals `json:"products"`
	Totals    WBFinanceTotals   `json:"totals"`
	Changes   []WBFinanceChange `json:"changes"`
}

type wbAmounts struct{ revenue, commission, logistics, pay, other big.Rat }

type wbProductAmounts struct {
	wbAmounts
	netUnits  int64
	ambiguous bool
}

func (a *wbAmounts) add(b *wbAmounts) {
	a.revenue.Add(&a.revenue, &b.revenue)
	a.commission.Add(&a.commission, &b.commission)
	a.logistics.Add(&a.logistics, &b.logistics)
	a.pay.Add(&a.pay, &b.pay)
	a.other.Add(&a.other, &b.other)
}

func (a *wbAmounts) totals() WBFinanceTotals {
	bank := a.bankPayment()
	return WBFinanceTotals{
		Revenue: a.revenue.FloatString(2), Commission: a.commission.FloatString(2),
		Logistics: a.logistics.FloatString(2), ForPay: a.pay.FloatString(2),
		Other: a.other.FloatString(2), BankPayment: bank.FloatString(2),
	}
}

func (a *wbAmounts) bankPayment() *big.Rat {
	bank := new(big.Rat).Sub(&a.pay, &a.logistics)
	return bank.Sub(bank, &a.other)
}

var wbDecimalPattern = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?(?:[eE]([+-]?[0-9]+))?$`)

func wbValue(raw string) (*big.Rat, bool) {
	if raw == "" {
		return new(big.Rat), true
	}
	// Accepted inputs originate in the decimal adapter. Refuse rational fractions
	// and unbounded values if the repository is called by another client.
	if len(raw) > 128 {
		return nil, false
	}
	match := wbDecimalPattern.FindStringSubmatch(raw)
	if match == nil {
		return nil, false
	}
	if match[1] != "" {
		exponent, e := strconv.Atoi(match[1])
		if e != nil || exponent < -128 || exponent > 128 {
			return nil, false
		}
	}
	v, ok := new(big.Rat).SetString(raw)
	return v, ok && v.Num().BitLen() <= 512 && v.Denom().BitLen() <= 512
}

func wbPositiveID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
}

// Keep the monetary fields accepted by the financial adapter explicit. A new
// field requires review before it can enter persisted statements or reconciliation.
var wbMoneyFields = []string{
	"retailAmount", "retailPriceWithDisc", "ppvzSalesCommission", "forPay", "vw", "vwNds", "acquiringFee",
	"deliveryService", "penalty", "additionalPayment", "rebillLogisticCost", "paidStorage", "deduction", "paidAcceptance",
	"installmentCofinancingAmount", "cashbackAmount", "cashbackDiscount", "cashbackCommissionChange", "paymentSchedule",
}

func wbRawFields(row WBFinanceInput) (map[string]*big.Rat, error) {
	result := make(map[string]*big.Rat, len(wbMoneyFields))
	for field := range row.Fields {
		if !slices.Contains(wbMoneyFields, field) || row.Fields[field] == "" {
			return nil, ErrWBReconciliation
		}
	}
	for _, field := range wbMoneyFields {
		v, ok := wbValue(row.Fields[field])
		if !ok {
			return nil, ErrWBReconciliation
		}
		result[field] = v
	}
	return result, nil
}

func wbDocumentSign(row WBFinanceInput, raw map[string]*big.Rat) (int64, error) {
	switch row.DocType {
	case "Продажа", "Возврат":
		if row.Quantity == 2 && (raw["forPay"].Sign() != 0 || raw["retailAmount"].Sign() != 0) {
			return 0, ErrWBReconciliation
		}
		if row.DocType == "Продажа" {
			return 1, nil
		}
		return -1, nil
	case "":
		for _, field := range []string{"forPay", "retailAmount", "vw", "vwNds", "cashbackAmount", "cashbackCommissionChange"} {
			if raw[field].Sign() != 0 {
				return 0, ErrWBReconciliation
			}
		}
		return 0, nil
	default:
		return 0, ErrWBReconciliation
	}
}

func wbLineAmounts(row WBFinanceInput) (wbAmounts, error) {
	raw, err := wbRawFields(row)
	if err != nil {
		return wbAmounts{}, err
	}
	var out wbAmounts
	sign, err := wbDocumentSign(row, raw)
	if err != nil {
		return out, err
	}
	// The WB summary uses sales minus returns, preserving the raw sign of
	// each value, including negative corrections on return documents.
	factor := big.NewRat(sign, 1)
	out.revenue.Mul(raw["retailAmount"], factor)
	out.pay.Mul(raw["forPay"], factor)
	out.commission.Add(raw["vw"], raw["vwNds"])
	out.commission.Mul(&out.commission, factor)
	out.logistics.Set(raw["deliveryService"])
	for _, field := range []string{"paidStorage", "paidAcceptance", "penalty", "deduction", "additionalPayment", "paymentSchedule"} {
		out.other.Add(&out.other, raw[field])
	}
	for _, field := range []string{"cashbackAmount", "cashbackCommissionChange"} {
		var signed big.Rat
		out.other.Add(&out.other, signed.Mul(raw[field], factor))
	}
	// forPay already includes the sales commission and acquiring fee. Never
	// subtract the displayed commission from it again.
	return out, nil
}

func buildWBStatement(account, from, to string, checkedAt time.Time, rows []WBFinanceInput, controls []WBFinanceControl) (WBStatement, error) {
	first, e1 := time.Parse(time.DateOnly, from)
	last, e2 := time.Parse(time.DateOnly, to)
	if !validCatalogText(account, 80) || e1 != nil || e2 != nil || last.Before(first) || checkedAt.IsZero() {
		return WBStatement{}, ErrWBReconciliation
	}
	// ponytail: bound the in-memory local statement to 100,000 rows; larger
	// imports should be split by week until an indexed store is available.
	if len(rows) > 100_000 {
		return WBStatement{}, errors.New("финансовый отчет Wildberries превышает 100 000 строк. Выберите более короткий период")
	}
	result := WBStatement{Account: account, From: from, To: to, CheckedAt: checkedAt.UTC().Format(time.RFC3339Nano), Rows: make([]WBFinanceRow, 0, len(rows)), Products: []WBProductTotals{}}
	totals, bySKU, err := wbAggregate(rows, controls, &result.Rows)
	if err != nil {
		return WBStatement{}, err
	}
	result.Totals = totals.totals()
	for sku, p := range bySKU {
		product := WBProductTotals{SKU: sku, NetUnits: p.netUnits, WBFinanceTotals: p.totals()}
		if sku != "" && p.netUnits > 0 && !p.ambiguous {
			product.PerUnit = new(big.Rat).Quo(p.bankPayment(), big.NewRat(p.netUnits, 1)).FloatString(2)
		}
		result.Products = append(result.Products, product)
	}
	slices.SortFunc(result.Products, func(a, b WBProductTotals) int { return cmp.Compare(a.SKU, b.SKU) })
	result.Confirmed = true
	slices.SortFunc(result.Rows, func(a, b WBFinanceRow) int { return cmp.Compare(a.ID, b.ID) })
	return result, nil
}

func wbAggregate(rows []WBFinanceInput, controls []WBFinanceControl, output *[]WBFinanceRow) (wbAmounts, map[string]*wbProductAmounts, error) {
	byReport := make(map[string]*wbAmounts)
	bySKU := make(map[string]*wbProductAmounts)
	seen := make(map[string]bool, len(rows))
	var totals wbAmounts
	for _, input := range rows {
		id := input.ReportID + ":" + input.RowID
		if !wbPositiveID(input.ReportID) || !wbPositiveID(input.RowID) || seen[id] {
			return wbAmounts{}, nil, ErrWBReconciliation
		}
		seen[id] = true
		amounts, err := wbLineAmounts(input)
		if err != nil {
			return wbAmounts{}, nil, err
		}
		if byReport[input.ReportID] == nil {
			byReport[input.ReportID] = new(wbAmounts)
		}
		byReport[input.ReportID].add(&amounts)
		input.Fields = maps.Clone(input.Fields)
		if len(input.Fields) == 0 {
			input.Fields = nil
		}
		collectWBProduct(bySKU, input, &amounts)
		totals.add(&amounts)
		t := amounts.totals()
		*output = append(*output, WBFinanceRow{ID: id, SKU: input.SKU, Kind: input.Kind, Amount: t.Revenue, Commission: t.Commission, Logistics: t.Logistics, ForPay: t.ForPay, Other: t.Other, BankPayment: t.BankPayment, Input: input})
	}
	if err := wbVerifyControls(byReport, controls); err != nil {
		return wbAmounts{}, nil, err
	}
	return totals, bySKU, nil
}

func collectWBProduct(products map[string]*wbProductAmounts, row WBFinanceInput, amounts *wbAmounts) {
	p := products[row.SKU]
	if p == nil {
		p = new(wbProductAmounts)
		products[row.SKU] = p
	}
	p.add(amounts)
	if row.Quantity == 1 {
		if row.Kind != row.DocType {
			p.ambiguous = true
			return
		}
		switch row.Kind {
		case "Продажа":
			p.netUnits++
		case "Возврат":
			p.netUnits--
		default:
			p.ambiguous = true
		}
	}
	if (row.Kind == "Продажа" || row.Kind == "Возврат") && row.Quantity != 1 {
		p.ambiguous = true
	}
}

func wbVerifyControls(reports map[string]*wbAmounts, controls []WBFinanceControl) error {
	for _, control := range controls {
		amounts, exists := reports[control.ReportID]
		if !exists {
			return fmt.Errorf("%w: отсутствуют строки отчета %s", ErrWBReconciliation, control.ReportID)
		}
		if err := wbVerifyControl(amounts, control); err != nil {
			return err
		}
		delete(reports, control.ReportID)
	}
	if len(reports) != 0 {
		return fmt.Errorf("%w: нет контрольных итогов", ErrWBReconciliation)
	}
	return nil
}

func wbVerifyControl(amounts *wbAmounts, control WBFinanceControl) error {
	for _, check := range []struct {
		field, expected string
		actual          *big.Rat
	}{
		{"выручка", control.Revenue, &amounts.revenue},
		{"к перечислению", control.ForPay, &amounts.pay},
		{"к оплате", control.BankPayment, amounts.bankPayment()},
	} {
		expected, ok := wbValue(check.expected)
		if !ok || check.expected == "" {
			return ErrWBReconciliation
		}
		if check.actual.Cmp(expected) != 0 {
			return fmt.Errorf("%w: отчет %s, %s: %s / %s (журнал / контроль)", ErrWBReconciliation, control.ReportID, check.field, check.actual.RatString(), check.expected)
		}
	}
	return nil
}

func sameWBWindow(s WBStatement, account, from, to string) bool {
	return s.Account == account && s.From == from && s.To == to
}

// WBStatement returns the last saved statement for the given window.
func (l *Ledger) WBStatement(account, from, to string) (WBStatement, error) {
	state, err := l.repository.Read()
	if err != nil {
		return WBStatement{}, err
	}
	if i := slices.IndexFunc(state.WBStatements, func(s WBStatement) bool { return sameWBWindow(s, account, from, to) }); i >= 0 {
		return state.WBStatements[i], nil
	}
	return WBStatement{Account: account, From: from, To: to}, nil
}

// ReplaceWBStatement verifies and atomically saves a statement.
func (l *Ledger) ReplaceWBStatement(account, from, to string, checkedAt time.Time, rows []WBFinanceInput, controls []WBFinanceControl) (WBStatement, error) {
	result, err := buildWBStatement(account, from, to, checkedAt, rows, controls)
	if err != nil {
		return WBStatement{}, err
	}
	err = l.repository.Update(func(state *State) (bool, error) {
		i := slices.IndexFunc(state.WBStatements, func(s WBStatement) bool { return sameWBWindow(s, account, from, to) })
		if i < 0 {
			// ponytail: keep per-window full snapshots in the existing local ledger.
			// Move to an indexed store once overlapping weekly history makes file reads slow.
			state.WBStatements = append(state.WBStatements, result)
			return true, nil
		}
		previous := state.WBStatements[i]
		last, _ := time.Parse(time.RFC3339Nano, previous.CheckedAt)
		if !checkedAt.After(last) {
			result = previous
			return false, nil
		}
		result.Changes = wbRevisions(previous, result)
		state.WBStatements[i] = result
		return true, nil
	})
	return result, err
}

func wbRevisions(old, next WBStatement) []WBFinanceChange {
	changes := slices.Clone(old.Changes)
	byID := make(map[string]WBFinanceRow, len(old.Rows))
	for _, row := range old.Rows {
		byID[row.ID] = row
	}
	for _, row := range next.Rows {
		prev, exists := byID[row.ID]
		if !exists {
			changes = append(changes, WBFinanceChange{ID: row.ID, Kind: "added", Current: row.BankPayment, At: next.CheckedAt})
			continue
		}
		delete(byID, row.ID)
		if !sameWBInput(prev.Input, row.Input) {
			changes = append(changes, WBFinanceChange{ID: row.ID, Kind: "revised", Previous: prev.BankPayment, Current: row.BankPayment, At: next.CheckedAt})
		}
	}
	for _, row := range old.Rows {
		if _, exists := byID[row.ID]; exists {
			changes = append(changes, WBFinanceChange{ID: row.ID, Kind: "removed", Previous: row.BankPayment, At: next.CheckedAt})
		}
	}
	return changes
}

func sameWBInput(a, b WBFinanceInput) bool {
	if !maps.Equal(a.Fields, b.Fields) {
		return false
	}
	a.Fields, b.Fields = nil, nil
	return reflect.DeepEqual(a, b)
}
