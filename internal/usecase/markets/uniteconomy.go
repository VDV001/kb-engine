package markets

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

// SKUEconomy — деньги товара за период из начислений Ozon (#580).
// Рекламные списания без SKU входят только в деньги магазина.
type SKUEconomy struct {
	SKU   string
	Units int // продано штук за вычетом возвратов
	ShopEconomy
	UnitCost domain.Money // себестоимость штуки
	HasCost  bool
	unitFees map[string]domain.Money
}

// UnitExpenses gives observed expenses for the calculator. A missing key
// means no relevant accrual or a denominator unavailable for this period.
func (e SKUEconomy) UnitExpenses() map[string]float64 {
	out := make(map[string]float64, len(e.unitFees))
	if e.Units <= 0 || e.Sales.Kopecks() <= 0 {
		return out
	}
	for kind, fee := range e.unitFees {
		if fee.Kopecks() > 0 { // чистое возмещение не является расходом
			continue
		}
		if kind == "logistics" || kind == "returns" {
			out[kind] = -float64(fee.Kopecks()) / (100 * float64(e.Units))
			continue
		}
		if rate := -float64(fee.Kopecks()) * 100 / float64(e.Sales.Kopecks()); rate <= 100 {
			out[kind] = rate
		}
	}
	return out
}

func unitFeeKind(a OzonAccrual) string {
	switch a.Kind {
	case AccrualCommission:
		return "commission"
	case AccrualService:
		switch a.TypeID {
		case 29, 32, 98: // прямая логистика и доставка до места выдачи
			return "logistics"
		case 45, 59: // обработка возвратов и обратная логистика
			return "returns"
		case 1:
			return "acquiring"
		case 41, 54:
			return "advertising"
		}
	}
	return ""
}

// Cost — себестоимость проданного: штука × проданные штуки.
// Возвратов за период больше, чем продаж (продано раньше окна) — себестоимости
// нет: товар вернулся на склад, а не продан в минус (ревью #598).
func (e SKUEconomy) Cost() domain.Money {
	if !e.HasCost {
		return domain.Money{}
	}
	return domain.NewMoney(e.UnitCost.Kopecks() * int64(max(e.Units, 0)))
}

// Profit — на счет минус себестоимость: прибыль товара до рекламы и налогов.
func (e SKUEconomy) Profit() domain.Money { return e.Total.Sub(e.Cost()) }

// OzonSKUEconomy sums accruals by SKU, больше на счет — выше; costOf —
// себестоимость штуки SKU. Строки без SKU (реклама, документы) — не товар.
func OzonSKUEconomy(acc []OzonAccrual, costOf func(sku string) (domain.Money, bool)) []SKUEconomy {
	at := map[string]int{}
	var out []SKUEconomy
	unassignedAds := false
	for _, a := range acc {
		kind := unitFeeKind(a)
		if a.SKU == "" {
			unassignedAds = unassignedAds || kind == "advertising"
			continue
		}
		i, ok := at[a.SKU]
		if !ok {
			i = len(out)
			at[a.SKU] = i
			out = append(out, SKUEconomy{SKU: a.SKU})
		}
		e := &out[i]
		e.add(a)
		if kind != "" {
			if e.unitFees == nil {
				e.unitFees = make(map[string]domain.Money)
			}
			e.unitFees[kind] = e.unitFees[kind].Add(a.Amount)
		}
		if a.Kind == AccrualSale { // продажа — плюс штуки, возврат (минус) — минус
			switch {
			case a.Amount.Kopecks() > 0:
				e.Units += a.Qty
			case a.Amount.Kopecks() < 0:
				e.Units -= a.Qty
			}
		}
	}
	for i := range out {
		out[i].UnitCost, out[i].HasCost = costOf(out[i].SKU)
		if unassignedAds {
			delete(out[i].unitFees, "advertising")
		}
	}
	slices.SortFunc(out, func(a, b SKUEconomy) int {
		return cmp.Or(cmp.Compare(b.Total.Kopecks(), a.Total.Kopecks()), cmp.Compare(a.SKU, b.SKU))
	})
	return out
}

// ErrNoCostColumns — в таблице нет колонок «артикул» и «себестоимость».
var ErrNoCostColumns = errors.New("в таблице нет колонок «артикул» и «себестоимость»")

// CostRowStatus is the disposition of a row in a cost import.
type CostRowStatus string

const (
	// CostApplied identifies the row whose value was saved.
	CostApplied CostRowStatus = "applied"
	// CostRejected identifies a row with an invalid article or amount.
	CostRejected CostRowStatus = "rejected"
	// CostSuperseded identifies a valid row replaced by a later row for that article.
	CostSuperseded CostRowStatus = "superseded"
)

// CostRow describes the source row and its effect on the final import.
type CostRow struct {
	Line, SupersededBy int
	Article, Raw       string
	Status             CostRowStatus
	Value              domain.Money
	Reason             string
}

// CostSheet includes the accepted values, the original warnings and the
// disposition of every nonblank row below the header.
type CostSheet struct {
	Costs    map[string]domain.Money
	Problems []Problem
	Rows     []CostRow
}

// ReadCosts reads a cost table: строка заголовка с колонками «артикул» и
// «себестоимость», дальше по строке на артикул. Сумма — как ее пишет человек
// («1 250,50 ₽») или число из Excel (до копейки). Номера строк — с 1, как в Excel.
func ReadCosts(rows [][]string) (map[string]domain.Money, []Problem, error) {
	sheet, err := ReadCostSheet(rows)
	return sheet.Costs, sheet.Problems, err
}

// ReadCostSheet parses the costs and records rejected and superseded rows.
func ReadCostSheet(rows [][]string) (CostSheet, error) {
	h, ac, cc := costHeader(rows)
	if h < 0 {
		return CostSheet{}, ErrNoCostColumns
	}
	out := CostSheet{Costs: map[string]domain.Money{}}
	accepted := map[string]int{}
	for i := h + 1; i < len(rows); i++ {
		raw := cell(rows[i], cc)
		art, value := strings.TrimSpace(cell(rows[i], ac)), strings.TrimSpace(raw)
		if art == "" && value == "" {
			continue
		}
		line := i + 1
		m, why := costOf(art, value, true)
		record := CostRow{Line: line, Article: art, Raw: raw, Value: m}
		if why != "" {
			out.Problems = append(out.Problems, Problem{Row: line, Reason: why})
			record.Status, record.Reason = CostRejected, why
		} else {
			if prev, dup := accepted[art]; dup {
				previous := &out.Rows[prev]
				out.Problems = append(out.Problems, Problem{Row: line, Reason: fmt.Sprintf("артикул «%s» уже был в строке %d — взята эта строка", art, previous.Line)})
				previous.Status = CostSuperseded
			}
			accepted[art] = len(out.Rows)
			out.Costs[art] = m
			record.Status = CostApplied
		}
		out.Rows = append(out.Rows, record)
	}
	for i, row := range out.Rows {
		if row.Status == CostSuperseded {
			out.Rows[i].SupersededBy = out.Rows[accepted[row.Article]].Line
		}
	}
	return out, nil
}

// costHeader finds the header row and its two columns; -1 — нет. Из колонок
// «артикул» берется артикул продавца: «Артикул Ozon» с ним не совпадет (ревью #598).
func costHeader(rows [][]string) (row, art, cost int) {
	for i, r := range rows {
		art, cost = -1, -1
		seller := false
		for j, c := range r {
			c = strings.ToLower(c)
			switch {
			case strings.Contains(c, "артикул") && (art < 0 || !seller && strings.Contains(c, "продав")):
				art, seller = j, strings.Contains(c, "продав")
			case cost < 0 && strings.Contains(c, "себестоим"):
				cost = j
			}
		}
		if art >= 0 && cost >= 0 {
			return i, art, cost
		}
	}
	return -1, -1, -1
}

// ErrBadCost — себестоимость не число или меньше нуля.
var ErrBadCost = errors.New("себестоимость не принята")

// ErrNoArticle — себестоимость без артикула.
var ErrNoArticle = errors.New("нет артикула")

// ParseCost reads one cost as a person types it: «1 250,50», «480 ₽». Строже
// файла: доли копейки и «1e3» — опечатка, а не число Excel (ревью #598).
func ParseCost(article, raw string) (domain.Money, error) {
	if strings.TrimSpace(article) == "" {
		return domain.Money{}, ErrNoArticle
	}
	m, why := costOf(article, strings.TrimSpace(raw), false)
	if why != "" {
		return domain.Money{}, fmt.Errorf("%w: %s", ErrBadCost, why)
	}
	return m, nil
}

// costOf reads one cost; why — почему не принята. fromFile — число из Excel
// с хвостом дробей округляется до копейки; у ввода руками — нет.
func costOf(art, raw string, fromFile bool) (domain.Money, string) {
	switch {
	case art == "":
		return domain.Money{}, "нет артикула"
	case raw == "":
		return domain.Money{}, fmt.Sprintf("у «%s» нет себестоимости", art)
	}
	m, err := domain.ParseMoney(raw)
	if err != nil && !fromFile {
		return domain.Money{}, fmt.Sprintf("у «%s» себестоимость не число: «%s»", art, raw)
	}
	if err != nil { // число из Excel с хвостом дробей — до копейки
		f, ferr := strconv.ParseFloat(strings.ReplaceAll(raw, ",", "."), 64)
		if ferr != nil {
			return domain.Money{}, fmt.Sprintf("у «%s» себестоимость не число: «%s»", art, raw)
		}
		if m, err = domain.MoneyFromFloat(f); err != nil {
			return domain.Money{}, fmt.Sprintf("у «%s» себестоимость не число: «%s»", art, raw)
		}
	}
	if m.Kopecks() < 0 {
		return domain.Money{}, fmt.Sprintf("у «%s» себестоимость меньше нуля", art)
	}
	return m, ""
}
