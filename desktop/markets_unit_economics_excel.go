package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/unitxlsx"
	"github.com/daniil/kb-engine/internal/domain"
)

type unitEconomicsProduct struct {
	SKU     string `json:"sku"`
	Name    string `json:"name"`
	Article string `json:"article"`
	Period  string `json:"period"`
	From    string `json:"from"`
	To      string `json:"to"`
}

type unitEconomicsExport struct {
	Product unitEconomicsProduct `json:"product"`
	Fields  unitEconomicsInput   `json:"fields"`
	Sources map[string]string    `json:"sources"`
}

// MarketsUnitEconomicsExcel exports the calculated scenario selected in the card.
func (a *App) MarketsUnitEconomicsExcel(req unitEconomicsExport) (string, error) {
	if strings.TrimSpace(req.Product.SKU) == "" {
		return "", errors.New("для экспорта выберите товар с SKU")
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: "Сохранить юнит-экономику", DefaultFilename: "Юнит-экономика Ozon.xlsx",
		Filters: []runtime.FileFilter{{DisplayName: "Excel", Pattern: "*.xlsx"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	full := xlsxPath(path)
	if err := writeUnitEconomicsExcel(full, req); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("файл %s уже есть. Выберите другое имя", filepath.Base(full))
		}
		return "", err
	}
	return full, nil
}

func writeUnitEconomicsExcel(path string, req unitEconomicsExport) error {
	rows, err := unitEconomicsRows(req)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return localfiles.PublishNew(root, filepath.Base(path), 0o600, func(out io.Writer) error {
		return unitxlsx.Write(out, rows)
	})
}

const (
	unitRub         = "₽ за штуку"
	unitShare       = "%"
	unitShareOfSale = "% от цены"
)

func unitEconomicsRows(req unitEconomicsExport) ([]unitxlsx.Row, error) {
	in, err := parseUnitEconomics(req.Fields)
	if err != nil {
		return nil, err
	}
	result, err := domain.NewUnitEconomics(in)
	if err != nil {
		return nil, err
	}
	product := req.Product
	rows := []unitxlsx.Row{
		{Label: "SKU", Value: product.SKU},
		{Label: "Товар", Value: product.Name},
		{Label: "Артикул", Value: product.Article},
		{Label: "Период исходных данных", Value: product.Period},
		{Label: "Начало периода", Value: product.From},
		{Label: "Конец периода", Value: product.To},
		{Label: "Единица расчета", Value: "Одна выкупленная штука", Note: "Резерв возвратов указан ниже. Изменение спроса и доли выкупа не учитывается."},
	}
	rows = append(rows, unitEconomicsAssumptions(req, in)...)
	view := viewUnitEconomics(result)
	return append(rows,
		unitxlsx.Row{Label: "Прибыль на штуку", Value: unitExcelValue(view.Profit), Unit: unitRub, Note: "Цена за вычетом себестоимости, фиксированных расходов и процентных удержаний"},
		unitxlsx.Row{Label: "Маржа", Value: unitExcelValue(view.Margin), Unit: unitShare, Note: "Прибыль ÷ цена × 100%"},
		unitxlsx.Row{Label: "ROI", Value: unitExcelValue(view.ROI), Unit: unitShare, Note: cmp.Or(view.ROIUnavailable, "Прибыль ÷ себестоимость × 100%")},
		unitxlsx.Row{Label: "Цена безубыточности", Value: unitExcelValue(view.BreakEven), Unit: unitRub,
			Note: cmp.Or(view.BreakEvenReason, "Порог покрытия расходов с отдельным округлением каждого процентного удержания")},
	), nil
}

func unitEconomicsAssumptions(req unitEconomicsExport, in domain.UnitEconomicsInput) []unitxlsx.Row {
	f := req.Fields
	rows := make([]unitxlsx.Row, 0, 10)
	for _, item := range [...]struct {
		key, label, raw, unit string
		amount                domain.Money
	}{
		{"price", "Цена продажи", f.Price, unitRub, in.Price},
		{"cost", "Себестоимость", f.Cost, unitRub, in.Cost},
		{"logistics", "Логистика", f.Logistics, unitRub, in.Logistics},
		{"lastMile", "Последняя миля отдельно", f.LastMile, unitRub, in.LastMile},
		{"storage", "Хранение", f.Storage, unitRub, in.Storage},
		{"returns", "Резерв на возвраты", f.Returns, unitRub, in.Returns},
		{"commission", "Комиссия", f.Commission, unitShareOfSale, domain.NewMoney(in.CommissionBP)},
		{"acquiring", "Эквайринг", f.Acquiring, unitShareOfSale, domain.NewMoney(in.AcquiringBP)},
		{"advertising", "Реклама (ДРР)", f.Advertising, unitShareOfSale, domain.NewMoney(in.AdvertisingBP)},
		{"tax", "Налог", f.Tax, unitShareOfSale, domain.NewMoney(in.TaxBP)},
	} {
		row := unitxlsx.Row{Label: item.label, Unit: item.unit}
		if strings.TrimSpace(item.raw) == "" {
			row.Note = "Нет данных, в расчете 0"
		} else {
			row.Value = unitExcelValue(item.amount.String())
			row.Note = req.Sources[item.key]
		}
		rows = append(rows, row)
	}
	return rows
}

func unitExcelValue(decimal string) any {
	if decimal == "" {
		return nil
	}
	digits := strings.TrimLeft(strings.ReplaceAll(strings.TrimPrefix(decimal, "-"), ".", ""), "0")
	// Excel retains 15 significant digits in numeric cells. Store larger
	// figures as literal text so the export preserves the calculated amount.
	if len(digits) > 15 {
		return decimal
	}
	value, err := strconv.ParseFloat(decimal, 64)
	if err != nil {
		return decimal
	}
	return value
}
