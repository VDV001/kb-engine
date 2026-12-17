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

const (
	marketDefaultWarehouse = "shared"
	marketReportLimit      = 100_000_000_000_000
)

type MarketMovementInput struct {
	OtherExpense       int64  `json:"otherExpense,omitzero"`
	Description        string `json:"description,omitempty"`
	Kind               string `json:"kind"`
	Date               string `json:"date"`
	Product            string `json:"product"`
	Channel            string `json:"channel"`
	Units              int64  `json:"units"`
	UnitPrice          int64  `json:"unitPrice"`
	Commission         int64  `json:"commission"`
	Logistics          int64  `json:"logistics"`
	Advertising        int64  `json:"advertising"`
	Warehouse          string `json:"warehouse,omitempty"`          // Empty aliases the shared warehouse.
	OriginalSaleID     int64  `json:"originalSaleId,omitzero"`      // Internal movement ID, for returns only.
	RestockDisposition string `json:"restockDisposition,omitempty"` // For returns: "sellable" or "unsellable".
}

type MarketMovement struct {
	id int64
	in MarketMovementInput
}

func NewMarketMovement(id int64, in MarketMovementInput) (*MarketMovement, error) {
	in.Product = strings.TrimSpace(in.Product)
	if id < 1 || (in.Product == "" && in.Kind != "charge") || !utf8.ValidString(in.Product) || strings.IndexFunc(in.Product, unicode.IsControl) >= 0 || len(in.Product) > 80 || !marketDate(in.Date) || (in.Kind != "charge" && in.Units < 1) || in.Units > 1_000_000 {
		return nil, ErrMarketMovement
	}
	if !utf8.ValidString(in.Warehouse) || strings.IndexFunc(in.Warehouse, unicode.IsControl) >= 0 {
		return nil, ErrMarketMovement
	}
	in.Warehouse = strings.TrimSpace(in.Warehouse)
	if len(in.Warehouse) > 80 {
		return nil, ErrMarketMovement
	}
	if in.Warehouse == "" {
		in.Warehouse = marketDefaultWarehouse
	}
	for _, amount := range []int64{in.UnitPrice, in.Commission, in.Logistics, in.Advertising, in.OtherExpense} {
		if amount < 0 || amount > 1_000_000_000 {
			return nil, ErrMarketMovement
		}
	}
	if in.Kind != "return" && (in.OriginalSaleID != 0 || in.RestockDisposition != "") {
		return nil, ErrMarketMovement
	}
	if in.Kind != "charge" && (in.OtherExpense != 0 || in.Description != "") {
		return nil, ErrMarketMovement
	}
	switch in.Kind {
	case "charge":
		in.Description = strings.TrimSpace(in.Description)
		if in.Product != "" || in.Units != 0 || in.UnitPrice != 0 || (in.Channel != "Ozon" && in.Channel != "Wildberries") ||
			in.Commission != 0 || in.Logistics != 0 || in.Advertising != 0 || in.OtherExpense <= 0 || in.Description == "" ||
			len(in.Description) > 240 || !utf8.ValidString(in.Description) || strings.IndexFunc(in.Description, unicode.IsControl) >= 0 {
			return nil, ErrMarketMovement
		}
	case "receipt":
		if in.Channel != "" || in.Commission != 0 || in.Logistics != 0 || in.Advertising != 0 {
			return nil, ErrMarketMovement
		}
	case "sale":
		if in.Channel != "Ozon" && in.Channel != "Wildberries" {
			return nil, ErrMarketMovement
		}
	case "return":
		if in.OriginalSaleID < 1 || in.OriginalSaleID == id ||
			(in.RestockDisposition != "sellable" && in.RestockDisposition != "unsellable") ||
			(in.Channel != "" && in.Channel != "Ozon" && in.Channel != "Wildberries") ||
			in.UnitPrice != 0 || in.Commission != 0 || in.Logistics != 0 || in.Advertising != 0 {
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
	Product   string `json:"product"`
	Warehouse string `json:"warehouse"`
	Units     int64  `json:"units"`
	Value     int64  `json:"value"`
}

// MarketReturn reports signed adjustments on the return date. It reverses
// revenue at the original sale price and keeps the original selling expenses.
// Only a sellable return credits cost back to stock. OriginalCost records the
// positive allocation cost for both dispositions, and Profit is Revenue - Cost.
type MarketReturn struct {
	ID int64 `json:"id"`
	MarketMovementInput
	Revenue      int64              `json:"revenue"`
	OriginalCost int64              `json:"originalCost"`
	Cost         int64              `json:"cost"`
	Profit       int64              `json:"profit"`
	Allocations  []MarketAllocation `json:"allocations"`
}

type MarketCharge struct {
	ID int64 `json:"id"`
	MarketMovementInput
}

type MarketLedger struct {
	Charges  []MarketCharge  `json:"charges"`
	Receipts []MarketReceipt `json:"receipts"`
	Sales    []MarketSale    `json:"sales"`
	Returns  []MarketReturn  `json:"returns"`
	Stock    []MarketStock   `json:"stock"`
}

type marketStockKey struct {
	product, warehouse string
}

func (in MarketMovementInput) stockKey() marketStockKey {
	return marketStockKey{product: in.Product, warehouse: in.Warehouse}
}

type marketReturnSource struct {
	sale      MarketMovementInput
	remaining []MarketAllocation
}

// CalculateMarketLedger replays movements by date and internal ID through to.
// The lower bound filters report rows, while stock reflects all replayed movements.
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
		processed += in.Units*in.UnitPrice + in.Commission + in.Logistics + in.Advertising + in.OtherExpense
		if processed > marketReportLimit {
			return MarketLedger{}, ErrMarketReportLimit
		}
	}
	ordered := slices.Clone(movements)
	slices.SortFunc(ordered, func(a, b MarketMovement) int {
		return cmp.Or(cmp.Compare(a.in.Date, b.in.Date), cmp.Compare(a.id, b.id))
	})
	view := MarketLedger{Charges: []MarketCharge{}, Receipts: []MarketReceipt{}, Sales: []MarketSale{}, Returns: []MarketReturn{}, Stock: []MarketStock{}}
	lots := make(map[marketStockKey][]MarketAllocation)
	sources := make(map[int64]marketReturnSource)
	seen := make(map[int64]bool)
	var soldCost int64
	for _, m := range ordered {
		in := m.in
		if to != "" && in.Date > to {
			break
		}
		if seen[m.id] {
			return MarketLedger{}, fmt.Errorf("%w: повтор операции №%d", ErrMarketMovement, m.id)
		}
		seen[m.id] = true
		key := in.stockKey()
		switch in.Kind {
		case "charge":
			if in.Date >= from {
				view.Charges = append(view.Charges, MarketCharge{ID: m.id, MarketMovementInput: in})
			}
		case "receipt":
			lots[key] = append(lots[key], MarketAllocation{ReceiptID: m.id, Date: in.Date, Units: in.Units, UnitPrice: in.UnitPrice})
			if in.Date >= from {
				view.Receipts = append(view.Receipts, MarketReceipt{ID: m.id, MarketMovementInput: in})
			}
		case "sale":
			allocations, queue, missing := takeMarketAllocations(lots[key], in.Units)
			if missing > 0 {
				return MarketLedger{}, fmt.Errorf("%w: %s, %s, склад %s, еще %d шт.", ErrMarketStock, in.Product, in.Date, in.Warehouse, missing)
			}
			lots[key] = queue
			cost := marketAllocationsCost(allocations)
			// Reselling restored stock can cycle the same cost through multiple sales.
			soldCost += cost
			if soldCost > marketReportLimit {
				return MarketLedger{}, ErrMarketReportLimit
			}
			sources[m.id] = marketReturnSource{sale: in, remaining: slices.Clone(allocations)}
			if in.Date >= from {
				revenue := in.Units * in.UnitPrice
				view.Sales = append(view.Sales, MarketSale{
					ID: m.id, MarketMovementInput: in, Revenue: revenue, Cost: cost,
					Profit: revenue - cost - in.Commission - in.Logistics - in.Advertising, Allocations: allocations,
				})
			}
		case "return":
			source, ok := sources[in.OriginalSaleID]
			if !ok || source.sale.stockKey() != key || (in.Channel != "" && in.Channel != source.sale.Channel) {
				return MarketLedger{}, fmt.Errorf("%w: исходная продажа №%d не найдена для возврата №%d", ErrMarketMovement, in.OriginalSaleID, m.id)
			}
			// ponytail: returns identify the sale, so partial returns consume its
			// allocations in order. Accept explicit portions if units become traceable.
			allocations, remaining, missing := takeMarketAllocations(source.remaining, in.Units)
			if missing > 0 {
				return MarketLedger{}, fmt.Errorf("%w: возврат №%d превышает доступное количество по продаже №%d на %d шт.", ErrMarketMovement, m.id, in.OriginalSaleID, missing)
			}
			source.remaining = remaining
			sources[in.OriginalSaleID] = source
			originalCost := marketAllocationsCost(allocations)
			var cost int64
			if in.RestockDisposition == "sellable" {
				// Re-enter FIFO on the return date, retaining original receipt provenance.
				lots[key] = append(lots[key], allocations...)
				cost = -originalCost
			}
			if in.Date >= from {
				in.Channel = source.sale.Channel
				revenue := -in.Units * source.sale.UnitPrice
				view.Returns = append(view.Returns, MarketReturn{
					ID: m.id, MarketMovementInput: in, Revenue: revenue, OriginalCost: originalCost,
					Cost: cost, Profit: revenue - cost, Allocations: allocations,
				})
			}
		default:
			return MarketLedger{}, ErrMarketMovement
		}
	}
	for key, queue := range lots {
		stock := MarketStock{Product: key.product, Warehouse: key.warehouse, Value: marketAllocationsCost(queue)}
		for _, lot := range queue {
			stock.Units += lot.Units
		}
		view.Stock = append(view.Stock, stock)
	}
	slices.SortFunc(view.Stock, func(a, b MarketStock) int {
		return cmp.Or(cmp.Compare(a.Product, b.Product), cmp.Compare(a.Warehouse, b.Warehouse))
	})
	return view, nil
}

// takeMarketAllocations consumes a FIFO prefix without sharing its mutable
// quantities with the caller's report rows or subsequent replays.
func takeMarketAllocations(queue []MarketAllocation, pending int64) (allocations, remaining []MarketAllocation, missing int64) {
	for pending > 0 && len(queue) > 0 {
		portion := queue[0]
		portion.Units = min(pending, portion.Units)
		pending -= portion.Units
		allocations = append(allocations, portion)
		queue[0].Units -= portion.Units
		if queue[0].Units == 0 {
			queue = queue[1:]
		}
	}
	return allocations, queue, pending
}

func marketAllocationsCost(allocations []MarketAllocation) int64 {
	var cost int64
	for _, portion := range allocations {
		cost += portion.Units * portion.UnitPrice
	}
	return cost
}
