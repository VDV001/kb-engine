package main

import (
	"crypto/rand"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/tablefile"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// Себестоимость товаров (#580): по артикулу продавца, у каждого кабинета своя,
// в costs.json рядом с настройками окна. Ключей и денег кабинета там нет —
// только то, что ввел человек, и результаты импорта.

// MarketsImportCosts reads a cost table (xlsx или csv) into cabinet id's costs.
func (a *App) MarketsImportCosts(id, path string) (costImport, error) {
	return a.settings.ImportCosts(id, path)
}

// MarketsSetCost sets one article's cost of cabinet id; "" — убрать.
func (a *App) MarketsSetCost(id, article, value string) (float64, error) {
	return a.settings.SetCost(id, article, value)
}

// costStore — кабинет → артикул → копейки.
type costStore map[string]map[string]int64

type costState struct {
	Version int                           `json:"version"`
	Costs   costStore                     `json:"costs"`
	Reports map[string][]costImportReport `json:"reports,omitempty"`
}

const costStateVersion = 1

type costImportReport struct {
	ID        string                `json:"id"`
	CreatedAt string                `json:"createdAt"`
	Applied   int                   `json:"applied"`
	Rejected  int                   `json:"rejected"`
	Rows      []costImportReportRow `json:"rows"`
}

type costImportReportRow struct {
	Line    int                   `json:"line"`
	Article string                `json:"article"`
	Raw     string                `json:"raw"`
	Status  markets.CostRowStatus `json:"status"`
	Value   string                `json:"value,omitempty"`
	Reason  string                `json:"reason,omitempty"`
}

func (f *folderSettings) costsPath() string { return filepath.Join(filepath.Dir(f.path), "costs.json") }

// readCosts reads the current state or a legacy cabinet-to-cost map. Under costMu.
func (f *folderSettings) readCosts() (costState, error) {
	raw, err := os.ReadFile(f.costsPath())
	state := costState{Version: costStateVersion, Costs: costStore{}, Reports: map[string][]costImportReport{}}
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return costState{}, err
	}

	var stored costState
	if err := jsonv2.Unmarshal(raw, &stored); err == nil && stored.Version != 0 {
		if stored.Version != costStateVersion {
			return costState{}, fmt.Errorf("себестоимость: неизвестная версия %d", stored.Version)
		}
		if stored.Costs == nil {
			stored.Costs = state.Costs
		}
		if stored.Reports == nil {
			stored.Reports = state.Reports
		}
		return stored, nil
	}
	var legacy costStore
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return costState{}, fmt.Errorf("себестоимость %s: %w", f.costsPath(), err)
	}
	if legacy != nil {
		state.Costs = legacy
	}
	return state, nil
}

// writeCosts replaces the costs and reports together. Under costMu.
// ponytail: all reports live in one file and are rewritten with each edit.
// For long import histories use a transactional store with indexed reports.
func (f *folderSettings) writeCosts(st costState) error {
	raw, err := jsonv2.Marshal(st, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	path := f.costsPath()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".costs-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// errNoOzon — кабинета с таким id нет среди подключений Ozon.
var errNoOzon = errors.New("кабинета Ozon нет в «Подключениях» — добавьте его")

// ozonCabinetConn returns the window's Ozon cabinet id: одна проверка для чтения
// кабинета и его себестоимости (ревью #598).
func (f *folderSettings) ozonCabinetConn(id string) (desktopconfig.Connection, error) {
	c, ok := f.snapshot().cfg.Connection(id)
	if !ok || c.Kind != desktopconfig.ConnOzon {
		return c, errNoOzon
	}
	return c, nil
}

// dropCosts forgets a removed cabinet's costs: вновь добавленный не получит чужие.
func (f *folderSettings) dropCosts(id string) error {
	f.costMu.Lock()
	defer f.costMu.Unlock()
	st, err := f.readCosts()
	if err != nil || (st.Costs[id] == nil && len(st.Reports[id]) == 0) {
		return err
	}
	delete(st.Costs, id)
	delete(st.Reports, id)
	return f.writeCosts(st)
}

// updateCosts changes one cabinet under the lock and persists the new state.
func (f *folderSettings) updateCosts(id string, change func(costState, map[string]int64)) error {
	f.costMu.Lock()
	defer f.costMu.Unlock()
	if _, err := f.ozonCabinetConn(id); err != nil {
		return err
	}
	st, err := f.readCosts()
	if err != nil {
		return err
	}
	if st.Costs[id] == nil {
		st.Costs[id] = map[string]int64{}
	}
	change(st, st.Costs[id])
	return f.writeCosts(st)
}

// ImportCosts applies valid rows and preserves the effective value for every
// rejected row in the report. Prices and report persist as one update.
func (f *folderSettings) ImportCosts(id, path string) (costImport, error) {
	rows, lines, err := tablefile.ReadWithLines(path)
	if err != nil {
		return costImport{}, err
	}
	sheet, err := markets.ReadCostSheet(rows)
	if err != nil {
		return costImport{}, err
	}
	out := costImport{Read: len(sheet.Costs), Problems: []nicheProblem{}, Costs: map[string]float64{}}
	err = f.updateCosts(id, func(st costState, prices map[string]int64) {
		for article, cost := range sheet.Costs {
			prices[article] = cost.Kopecks()
		}
		report := newCostImportReport(sheet, lines, prices)
		st.Reports[id] = append(st.Reports[id], report)
		out.Report = &report
	})
	if err != nil {
		return costImport{}, err
	}
	for article, cost := range sheet.Costs {
		out.Costs[article] = float64(cost.Kopecks()) / 100 // пересчет открытой карточки без загрузки кабинета
	}
	for _, problem := range sheet.Problems {
		out.Problems = append(out.Problems, nicheProblem{Row: problem.Row, Reason: problem.Reason})
	}
	return out, nil
}

func newCostImportReport(sheet markets.CostSheet, lines []int, prices map[string]int64) costImportReport {
	lineOf := func(line int) int {
		if len(lines) == 0 {
			return line
		}
		return lines[line-1]
	}
	report := costImportReport{
		ID: rand.Text(), CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Applied: len(sheet.Costs), Rows: make([]costImportReportRow, 0, len(sheet.Rows)),
	}
	for _, row := range sheet.Rows {
		entry := costImportReportRow{Line: lineOf(row.Line), Article: row.Article, Raw: row.Raw, Status: row.Status}
		switch row.Status {
		case markets.CostRejected:
			report.Rejected++
			entry.Reason = row.Reason
			if cost, ok := prices[row.Article]; ok {
				entry.Value = domain.NewMoney(cost).String()
			}
		case markets.CostSuperseded:
			entry.Reason = fmt.Sprintf("заменена строкой %d", lineOf(row.SupersededBy))
			entry.Value = row.Value.String()
		case markets.CostApplied:
			entry.Value = row.Value.String()
		}
		report.Rows = append(report.Rows, entry)
	}
	return report
}

// MarketsCostImportReport reads a saved import for this cabinet. Empty id
// selects the most recent report. Reading never rereads the source or applies prices.
func (a *App) MarketsCostImportReport(cabinetID, id string) (*costImportReport, error) {
	f := a.settings
	f.costMu.Lock()
	defer f.costMu.Unlock()
	if _, err := f.ozonCabinetConn(cabinetID); err != nil {
		return nil, err
	}
	state, err := f.readCosts()
	if err != nil {
		return nil, err
	}
	reports := state.Reports[cabinetID]
	for i := len(reports) - 1; i >= 0; i-- {
		if id == "" || reports[i].ID == id {
			return &reports[i], nil
		}
	}
	return nil, nil
}

// SetCost sets one article's cost of cabinet id; "" — убрать. Отдает
// сохраненное в рублях: окно считает по нему, а не по своему разбору ввода.
func (f *folderSettings) SetCost(id, article, value string) (float64, error) {
	article = strings.TrimSpace(article)
	if article == "" {
		return 0, markets.ErrNoArticle
	}
	if strings.TrimSpace(value) == "" {
		return 0, f.updateCosts(id, func(_ costState, m map[string]int64) { delete(m, article) })
	}
	c, err := markets.ParseCost(article, value)
	if err != nil {
		return 0, err
	}
	return float64(c.Kopecks()) / 100, f.updateCosts(id, func(_ costState, m map[string]int64) { m[article] = c.Kopecks() })
}

// costsOf returns cabinet id's costs by article.
func (f *folderSettings) costsOf(id string) (map[string]domain.Money, error) {
	f.costMu.Lock()
	defer f.costMu.Unlock()
	st, err := f.readCosts()
	if err != nil {
		return nil, err
	}
	out := map[string]domain.Money{}
	for a, k := range st.Costs[id] {
		out[a] = domain.NewMoney(k)
	}
	return out, nil
}

// rowsWithMoney fills the rows' money from accruals: на счет и прибыль до рекламы.
func rowsWithMoney(v *shopView, acc []markets.OzonAccrual, costs map[string]domain.Money) {
	article := map[string]string{}
	for _, p := range v.Products {
		article[p.SKU] = p.Article
	}
	at := map[string]markets.SKUEconomy{}
	for _, e := range markets.OzonSKUEconomy(acc, func(sku string) (domain.Money, bool) {
		c, ok := costs[article[sku]]
		return c, ok
	}) {
		at[e.SKU] = e
	}
	rub := func(m domain.Money) float64 { return float64(m.Kopecks()) / 100 }
	for i, p := range v.Products {
		e, ok := at[p.SKU]
		if !ok {
			if c, has := costs[p.Article]; has { // без начислений — себестоимость все равно видна в карточке
				v.Products[i].Money = &rowMoney{UnitCost: rub(c), HasCost: true}
			}
			continue
		}
		m := &rowMoney{Units: e.Units, Sales: rub(e.Sales), Commission: rub(e.Commission), Delivery: rub(e.Delivery), Partners: rub(e.Partners),
			Other: rub(e.Other.Add(e.Promotion)), Total: rub(e.Total), UnitCost: rub(e.UnitCost), HasCost: e.HasCost, Cost: rub(e.Cost())}
		v.Products[i].Money, v.Products[i].OnAccount = m, m.Total
		if len(v.Gaps) == 0 && (v.Economy == nil || v.Economy.Err == "") {
			v.Products[i].UnitExpenses = e.UnitExpenses()
		}
		if e.HasCost {
			pr := rub(e.Profit())
			v.Products[i].Profit = &pr
		}
	}
}
