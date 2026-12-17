package domain

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrMarketMovement    = errors.New("некорректная операция")
	ErrMarketStock       = errors.New("не хватает товара на дату продажи")
	ErrMarketPeriod      = errors.New("укажите корректный период")
	ErrMarketReportLimit = errors.New("сумма операций превышает предел проверочной версии: 1 трлн ₽")
)

type MarketMovementInput struct {
	Kind        string `json:"kind"`
	Date        string `json:"date"`
	Product     string `json:"product"`
	Channel     string `json:"channel"`
	Units       int64  `json:"units"`
	UnitPrice   int64  `json:"unitPrice"`
	Commission  int64  `json:"commission"`
	Logistics   int64  `json:"logistics"`
	Advertising int64  `json:"advertising"`
}

type MarketMovement struct {
	id int64
	in MarketMovementInput
}

func NewMarketMovement(id int64, in MarketMovementInput) (*MarketMovement, error) {
	in.Product = strings.TrimSpace(in.Product)
	if id < 1 || in.Product == "" || !utf8.ValidString(in.Product) || strings.IndexFunc(in.Product, unicode.IsControl) >= 0 || len(in.Product) > 80 || !marketDate(in.Date) || in.Units < 1 || in.Units > 1_000_000 {
		return nil, ErrMarketMovement
	}
	for _, amount := range []int64{in.UnitPrice, in.Commission, in.Logistics, in.Advertising} {
		if amount < 0 || amount > 1_000_000_000 {
			return nil, ErrMarketMovement
		}
	}
	switch in.Kind {
	case "receipt":
		if in.Channel != "" || in.Commission != 0 || in.Logistics != 0 || in.Advertising != 0 {
			return nil, ErrMarketMovement
		}
	case "sale":
		if in.Channel != "Ozon" && in.Channel != "Wildberries" {
			return nil, ErrMarketMovement
		}
	default:
		return nil, ErrMarketMovement
	}
	return &MarketMovement{id: id, in: in}, nil
}

func marketDate(s string) bool {
	parsed, err := time.Parse(time.DateOnly, s)
	return err == nil && parsed.Year() >= 1900 && parsed.Format(time.DateOnly) == s
}

type MarketReceipt struct {
	ID int64 `json:"id"`
	MarketMovementInput
}

type MarketAllocation struct {
	ReceiptID int64  `json:"receiptId"`
	Date      string `json:"date"`
	Units     int64  `json:"units"`
	UnitPrice int64  `json:"unitPrice"`
}

type MarketSale struct {
	ID int64 `json:"id"`
	MarketMovementInput
	Revenue     int64              `json:"revenue"`
	Cost        int64              `json:"cost"`
	Profit      int64              `json:"profit"`
	Allocations []MarketAllocation `json:"allocations"`
}

type MarketStock struct {
	Product string `json:"product"`
	Units   int64  `json:"units"`
	Value   int64  `json:"value"`
}

type MarketLedger struct {
	Receipts []MarketReceipt `json:"receipts"`
	Sales    []MarketSale    `json:"sales"`
	Stock    []MarketStock   `json:"stock"`
}

// CalculateMarketLedger applies all earlier stock movements before selecting sales
// for the requested period. Stock is valued at the end of that period.
func CalculateMarketLedger(movements []MarketMovement, from, to string) (MarketLedger, error) {
	if (from != "" && !marketDate(from)) || (to != "" && !marketDate(to)) || (to != "" && from > to) {
		return MarketLedger{}, ErrMarketPeriod
	}
	// Keep integer cents exact in JSON, JavaScript and Excel (15-digit limit).
	var processed int64
	for _, movement := range movements {
		in := movement.in
		if to != "" && in.Date > to {
			continue
		}
		processed += in.Units*in.UnitPrice + in.Commission + in.Logistics + in.Advertising
		if processed > 100_000_000_000_000 {
			return MarketLedger{}, ErrMarketReportLimit
		}
	}
	ordered := slices.Clone(movements)
	slices.SortFunc(ordered, func(a, b MarketMovement) int {
		return cmp.Or(cmp.Compare(a.in.Date, b.in.Date), cmp.Compare(a.id, b.id))
	})
	view := MarketLedger{Receipts: []MarketReceipt{}, Sales: []MarketSale{}, Stock: []MarketStock{}}
	lots := make(map[string][]MarketAllocation)
	for _, m := range ordered {
		in := m.in
		if to != "" && in.Date > to {
			break
		}
		if in.Kind == "receipt" {
			lots[in.Product] = append(lots[in.Product], MarketAllocation{ReceiptID: m.id, Date: in.Date, Units: in.Units, UnitPrice: in.UnitPrice})
			if in.Date >= from {
				view.Receipts = append(view.Receipts, MarketReceipt{ID: m.id, MarketMovementInput: in})
			}
			continue
		}
		sale := MarketSale{ID: m.id, MarketMovementInput: in, Revenue: in.Units * in.UnitPrice}
		pending := in.Units
		queue := lots[in.Product]
		for pending > 0 && len(queue) > 0 {
			portion := queue[0]
			portion.Units = min(pending, portion.Units)
			pending -= portion.Units
			sale.Cost += portion.Units * portion.UnitPrice
			sale.Allocations = append(sale.Allocations, portion)
			queue[0].Units -= portion.Units
			if queue[0].Units == 0 {
				queue = queue[1:]
			}
		}
		if pending > 0 {
			return MarketLedger{}, fmt.Errorf("%w: %s, %s, еще %d шт.", ErrMarketStock, in.Product, in.Date, pending)
		}
		lots[in.Product] = queue
		sale.Profit = sale.Revenue - sale.Cost - in.Commission - in.Logistics - in.Advertising
		if in.Date >= from {
			view.Sales = append(view.Sales, sale)
		}
	}
	for product, queue := range lots {
		stock := MarketStock{Product: product}
		for _, lot := range queue {
			stock.Units += lot.Units
			stock.Value += lot.Units * lot.UnitPrice
		}
		view.Stock = append(view.Stock, stock)
	}
	slices.SortFunc(view.Stock, func(a, b MarketStock) int { return cmp.Compare(a.Product, b.Product) })
	return view, nil
}
