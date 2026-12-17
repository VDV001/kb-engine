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
	// ErrMarketMovement indicates an invalid movement or an inconsistent movement reference.
	ErrMarketMovement = errors.New("некорректная операция")
	// ErrMarketStock indicates that a sale exceeds available stock on its date.
	ErrMarketStock = errors.New("не хватает товара на дату продажи")
	// ErrMarketPeriod indicates invalid or reversed report bounds.
	ErrMarketPeriod = errors.New("укажите корректный период")
	// ErrMarketReportLimit indicates that the ledger exceeds the precision limit for exports.
	ErrMarketReportLimit = errors.New("сумма операций превышает предел проверочной версии: 1 трлн ₽")
)

const (
	marketDefaultWarehouse = "shared"
	marketReportLimit      = 100_000_000_000_000
)

// MarketMovementInput contains the fields of a receipt, sale, return, or marketplace charge.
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

// MarketMovement is a validated ledger event with an internal ID.
type MarketMovement struct {
	id       int64
	in       MarketMovementInput
	imported bool
}

// NewImportedMarketMovement preserves reported sales even when historical purchase lots are missing.
func NewImportedMarketMovement(id int64, in MarketMovementInput) (*MarketMovement, error) {
	m, err := NewMarketMovement(id, in)
	if err != nil {
		return nil, err
	}
	m.imported = true
	return m, nil
}

// NewMarketMovement validates and normalizes a movement for ledger replay.
func NewMarketMovement(id int64, in MarketMovementInput) (*MarketMovement, error) {
	in.Product = strings.TrimSpace(in.Product)
	if !validMarketMovementInput(id, in) {
		return nil, ErrMarketMovement
	}
	if !cleanMarketText(in.Warehouse) {
		return nil, ErrMarketMovement
	}
	in.Warehouse = strings.TrimSpace(in.Warehouse)
	if len(in.Warehouse) > 80 {
		return nil, ErrMarketMovement
	}
	in.Warehouse = cmp.Or(in.Warehouse, marketDefaultWarehouse)
	if in.Kind == "charge" {
		in.Description = strings.TrimSpace(in.Description)
	}
	if !validMarketMovementKind(id, in) {
		return nil, ErrMarketMovement
	}
	return &MarketMovement{id: id, in: in}, nil
}

func validMarketText(s string, maxBytes int) bool {
	return len(s) <= maxBytes && cleanMarketText(s)
}

func cleanMarketText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validMarketMovementInput(id int64, in MarketMovementInput) bool {
	if id < 1 || !validMarketText(in.Product, 80) || !marketDate(in.Date) ||
		(in.Kind != "charge" && (in.Product == "" || in.Units < 1)) || in.Units > 1_000_000 {
		return false
	}
	for _, amount := range []int64{in.UnitPrice, in.Commission, in.Logistics, in.Advertising, in.OtherExpense} {
		if amount < 0 || amount > 1_000_000_000 {
			return false
		}
	}
	return true
}

func validMarketMovementKind(id int64, in MarketMovementInput) bool {
	if in.Kind != "return" && (in.OriginalSaleID != 0 || in.RestockDisposition != "") {
		return false
	}
	if in.Kind != "charge" && (in.OtherExpense != 0 || in.Description != "") {
		return false
	}
	switch in.Kind {
	case "charge":
		return validMarketCharge(in)
	case "receipt":
		return in.Channel == "" && !in.hasSellingExpenses()
	case "sale":
		return isMarketChannel(in.Channel)
	case "return":
		return validMarketReturn(id, in)
	default:
		return false
	}
}

func validMarketCharge(in MarketMovementInput) bool {
	return in.Product == "" && in.Units == 0 && in.UnitPrice == 0 && isMarketChannel(in.Channel) &&
		!in.hasSellingExpenses() && in.OtherExpense > 0 && in.Description != "" && validMarketText(in.Description, 240)
}

func validMarketReturn(id int64, in MarketMovementInput) bool {
	return in.OriginalSaleID > 0 && in.OriginalSaleID != id &&
		(in.RestockDisposition == "sellable" || in.RestockDisposition == "unsellable") &&
		(in.Channel == "" || isMarketChannel(in.Channel)) && in.UnitPrice == 0 && !in.hasSellingExpenses()
}

func isMarketChannel(channel string) bool {
	return channel == "Ozon" || channel == "Wildberries"
}

func (in MarketMovementInput) hasSellingExpenses() bool {
	return in.Commission != 0 || in.Logistics != 0 || in.Advertising != 0
}

func marketDate(s string) bool {
	parsed, err := time.Parse(time.DateOnly, s)
	return err == nil && parsed.Year() >= 1900 && parsed.Format(time.DateOnly) == s
}

func validMarketPeriod(from, to string) bool {
	return (from == "" || marketDate(from)) &&
		(to == "" || (marketDate(to) && from <= to))
}

// MarketReceipt is a reported stock intake at its purchase price.
type MarketReceipt struct {
	ID int64 `json:"id"`
	MarketMovementInput
}

// MarketAllocation records the quantity and cost drawn from a single receipt.
type MarketAllocation struct {
	ReceiptID   int64  `json:"receiptId"`
	Date        string `json:"date"`
	Units       int64  `json:"units"`
	UnitPrice   int64  `json:"unitPrice"`
	UnknownCost bool   `json:"unknownCost,omitzero"`
}

// MarketSale reports a sale with its FIFO cost, expenses, and profit.
type MarketSale struct {
	ID int64 `json:"id"`
	MarketMovementInput
	Revenue          int64              `json:"revenue"`
	Cost             int64              `json:"cost"`
	Profit           int64              `json:"profit"`
	Allocations      []MarketAllocation `json:"allocations"`
	UnknownCostUnits int64              `json:"unknownCostUnits,omitzero"`
}

// MarketStock reports remaining units and cost for a product at one warehouse.
type MarketStock struct {
	Product          string `json:"product"`
	Warehouse        string `json:"warehouse"`
	Units            int64  `json:"units"`
	Value            int64  `json:"value"`
	UnknownCostUnits int64  `json:"unknownCostUnits,omitzero"`
}

// MarketReturn reports signed adjustments on the return date. It reverses
// revenue at the original sale price and keeps the original selling expenses.
// Only a sellable return credits cost back to stock. OriginalCost records the
// positive allocation cost for both dispositions, and Profit is Revenue - Cost.
type MarketReturn struct {
	ID int64 `json:"id"`
	MarketMovementInput
	Revenue          int64              `json:"revenue"`
	OriginalCost     int64              `json:"originalCost"`
	Cost             int64              `json:"cost"`
	Profit           int64              `json:"profit"`
	Allocations      []MarketAllocation `json:"allocations"`
	UnknownCostUnits int64              `json:"unknownCostUnits,omitzero"`
}

// MarketCharge reports a marketplace expense that is separate from sales.
type MarketCharge struct {
	ID int64 `json:"id"`
	MarketMovementInput
}

// MarketLedger contains movement rows for the report period and stock at its end.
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

// CalculateMarketLedger replays movements through to, using receipts before
// sales and returns on the same business day and internal ID within each group.
// The lower bound filters report rows, while stock reflects all replayed movements.
func CalculateMarketLedger(movements []MarketMovement, from, to string) (MarketLedger, error) {
	if !validMarketPeriod(from, to) {
		return MarketLedger{}, ErrMarketPeriod
	}
	if err := checkMarketReportLimit(movements, to); err != nil {
		return MarketLedger{}, err
	}
	ordered := slices.Clone(movements)
	slices.SortFunc(ordered, func(a, b MarketMovement) int {
		return cmp.Or(cmp.Compare(a.in.Date, b.in.Date), cmp.Compare(a.replayOrder(), b.replayOrder()), cmp.Compare(a.id, b.id))
	})
	replay := marketReplay{
		view:    MarketLedger{Charges: []MarketCharge{}, Receipts: []MarketReceipt{}, Sales: []MarketSale{}, Returns: []MarketReturn{}, Stock: []MarketStock{}},
		lots:    make(map[marketStockKey][]MarketAllocation),
		sources: make(map[int64]marketReturnSource),
	}
	seen := make(map[int64]bool)
	for _, m := range ordered {
		if to != "" && m.in.Date > to {
			break
		}
		if seen[m.id] {
			return MarketLedger{}, fmt.Errorf("%w: повтор операции №%d", ErrMarketMovement, m.id)
		}
		seen[m.id] = true
		if err := replay.apply(m, m.in.Date >= from); err != nil {
			return MarketLedger{}, err
		}
	}
	replay.collectStock()
	return replay.view, nil
}

func (m MarketMovement) replayOrder() int {
	if m.in.Kind == "receipt" {
		return 0
	}
	return 1
}

func checkMarketReportLimit(movements []MarketMovement, to string) error {
	// Keep integer cents exact in JSON, JavaScript and Excel (15-digit limit).
	var processed int64
	for _, movement := range movements {
		in := movement.in
		if to != "" && in.Date > to {
			continue
		}
		processed += in.Units*in.UnitPrice + in.Commission + in.Logistics + in.Advertising + in.OtherExpense
		if processed > marketReportLimit {
			return ErrMarketReportLimit
		}
	}
	return nil
}

type marketReplay struct {
	view     MarketLedger
	lots     map[marketStockKey][]MarketAllocation
	sources  map[int64]marketReturnSource
	soldCost int64
}

func (r *marketReplay) apply(m MarketMovement, visible bool) error {
	in := m.in
	switch in.Kind {
	case "charge":
		if visible {
			r.view.Charges = append(r.view.Charges, MarketCharge{ID: m.id, MarketMovementInput: in})
		}
	case "receipt":
		key := in.stockKey()
		r.lots[key] = append(r.lots[key], MarketAllocation{ReceiptID: m.id, Date: in.Date, Units: in.Units, UnitPrice: in.UnitPrice})
		if visible {
			r.view.Receipts = append(r.view.Receipts, MarketReceipt{ID: m.id, MarketMovementInput: in})
		}
	case "sale":
		return r.applySale(m, visible)
	case "return":
		return r.applyReturn(m, visible)
	default:
		return ErrMarketMovement
	}
	return nil
}

func (r *marketReplay) applySale(m MarketMovement, visible bool) error {
	in := m.in
	key := in.stockKey()
	allocations, queue, missing := takeMarketAllocations(r.lots[key], in.Units)
	if missing > 0 {
		if !m.imported {
			return fmt.Errorf("%w: %s, %s, склад %s, еще %s", ErrMarketStock, in.Product, in.Date, in.Warehouse, formatMarketUnits(missing))
		}
		allocations = append(allocations, MarketAllocation{Units: missing, UnknownCost: true})
	}
	r.lots[key] = queue
	cost := marketAllocationsCost(allocations)
	// Reselling restored stock can cycle the same cost through multiple sales.
	r.soldCost += cost
	if r.soldCost > marketReportLimit {
		return ErrMarketReportLimit
	}
	r.sources[m.id] = marketReturnSource{sale: in, remaining: slices.Clone(allocations)}
	if visible {
		revenue := in.Units * in.UnitPrice
		r.view.Sales = append(r.view.Sales, MarketSale{
			ID: m.id, MarketMovementInput: in, Revenue: revenue, Cost: cost,
			Profit: revenue - cost - in.Commission - in.Logistics - in.Advertising, Allocations: allocations,
			UnknownCostUnits: unknownMarketCostUnits(allocations),
		})
	}
	return nil
}

func (r *marketReplay) applyReturn(m MarketMovement, visible bool) error {
	in := m.in
	key := in.stockKey()
	source, ok := r.sources[in.OriginalSaleID]
	if !ok || source.sale.stockKey() != key || (in.Channel != "" && in.Channel != source.sale.Channel) {
		return fmt.Errorf("%w: исходная продажа №%d не найдена для возврата №%d", ErrMarketMovement, in.OriginalSaleID, m.id)
	}
	// ponytail: returns identify the sale, so partial returns consume its
	// allocations in order. Accept explicit portions if units become traceable.
	allocations, remaining, missing := takeMarketAllocations(source.remaining, in.Units)
	if missing > 0 {
		return fmt.Errorf("%w: возврат №%d превышает доступное количество по продаже №%d на %s", ErrMarketMovement, m.id, in.OriginalSaleID, formatMarketUnits(missing))
	}
	source.remaining = remaining
	r.sources[in.OriginalSaleID] = source
	originalCost := marketAllocationsCost(allocations)
	var cost int64
	if in.RestockDisposition == "sellable" {
		// Re-enter FIFO on the return date, retaining original receipt provenance.
		r.lots[key] = append(r.lots[key], allocations...)
		cost = -originalCost
	}
	if visible {
		in.Channel = source.sale.Channel
		revenue := -in.Units * source.sale.UnitPrice
		r.view.Returns = append(r.view.Returns, MarketReturn{
			ID: m.id, MarketMovementInput: in, Revenue: revenue, OriginalCost: originalCost,
			Cost: cost, Profit: revenue - cost, Allocations: allocations,
			UnknownCostUnits: unknownMarketCostUnits(allocations),
		})
	}
	return nil
}

func formatMarketUnits(units int64) string {
	return fmt.Sprintf("%d шт.", units)
}

func (r *marketReplay) collectStock() {
	for key, queue := range r.lots {
		stock := MarketStock{Product: key.product, Warehouse: key.warehouse, Value: marketAllocationsCost(queue), UnknownCostUnits: unknownMarketCostUnits(queue)}
		for _, lot := range queue {
			stock.Units += lot.Units
		}
		r.view.Stock = append(r.view.Stock, stock)
	}
	slices.SortFunc(r.view.Stock, func(a, b MarketStock) int {
		return cmp.Or(cmp.Compare(a.Product, b.Product), cmp.Compare(a.Warehouse, b.Warehouse))
	})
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

func unknownMarketCostUnits(allocations []MarketAllocation) int64 {
	var units int64
	for _, portion := range allocations {
		if portion.UnknownCost {
			units += portion.Units
		}
	}
	return units
}
