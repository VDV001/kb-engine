package marketledger

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

var (
	errReportChanged = errors.New("данные изменились, обновите отчет перед сохранением")
	errFormat        = errors.New("выберите PDF, XLSX, DOCX или DOC")
	errConverter     = errors.New("не удалось подготовить документ, проверьте комплект DVK для macOS")
)

// ExportFile contains an already rendered attachment and its media type.
type ExportFile struct {
	Name string
	Type string
	Data []byte
}

type exportSection struct {
	name    string
	headers []string
	rows    [][]any
}

// Export renders the selected report snapshot in the requested document format.
func (d *Desk) Export(ctx context.Context, q Query, format string) (ExportFile, error) {
	mime := map[string]string{
		"pdf": "application/pdf", "xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "doc": "application/msword",
	}[format]
	if mime == "" {
		return ExportFile{}, errFormat
	}
	view, err := d.report(ctx, q)
	if err != nil {
		return ExportFile{}, err
	}
	if q.Revision != "" && q.Revision != view.Revision {
		return ExportFile{}, errReportChanged
	}
	sections := exportSections(q, view)
	var data []byte
	switch format {
	case "xlsx":
		data, err = exportXLSX(sections)
	case "pdf":
		pdfSections := append([]exportSection{sections[1], sections[0]}, sections[2:]...)
		data, err = exportPDF(ctx, "Управленческий отчет", "Итоги по выбранному периоду", pdfSections)
	case "docx":
		data, err = exportDOCX("Управленческий отчет", sections)
	case "doc":
		data, err = exportWord(ctx, sections)
	}
	if err != nil {
		return ExportFile{}, err
	}
	return ExportFile{Name: "DVK-Markets." + format, Type: mime, Data: data}, nil
}

func rub(cents int64) float64 { return float64(cents) / 100 }

func exportProfit(cents, unknownUnits int64) any {
	if unknownUnits > 0 {
		return "Расчет неполный"
	}
	return rub(cents)
}

func exportGroupProfit(g reportGroup, sourceGaps []string) any {
	for _, account := range sourceGaps {
		if g.Kind != "channel" || strings.HasPrefix(account, g.Name+"/") {
			return "Расчет неполный"
		}
	}
	return exportProfit(g.Profit, g.UnknownCostUnits)
}

func exportSections(q Query, view reportData) []exportSection {
	source := "Локальный журнал"
	if view.Demo {
		source = "Демоданные / Fake API и ручные операции"
	}
	meta := exportSection{name: "Отчет", headers: []string{"Параметр", "Значение"}, rows: [][]any{
		{"Период с", cmp.Or(q.From, "без ограничения")}, {"Период по", cmp.Or(q.To, "без ограничения")},
		{"Площадка", cmp.Or(q.Channel, "Все площадки")}, {"Источник", source},
		{"Кабинет", cmp.Or(q.Account, "Все кабинеты")}, {"Товар", cmp.Or(q.Product, "Все товары")},
		{"Метод", "FIFO · общий склад · прибыль до налогов"},
		{"Несопоставленные SKU", len(view.Unmapped)},
	}}
	totals := exportTotals(view)
	receipts, sales, allocations := exportMovements(view)
	sections := append([]exportSection{meta}, totals...)
	sections = append(sections, receipts, sales, allocations)
	return exportExceptions(view, sections)
}

func exportTotals(view reportData) []exportSection {
	summary := exportSection{name: "Показатели", headers: []string{"Показатель", "Значение"}}
	products := exportSection{name: "По товарам", headers: []string{"Товар", "Выручка, ₽", "Известный FIFO, ₽", "Прибыль, ₽", "Без FIFO, шт."}}
	channels := exportSection{name: "По площадкам", headers: []string{"Площадка", "Выручка, ₽", "Известный FIFO, ₽", "Прибыль, ₽", "Без FIFO, шт."}}
	for _, g := range view.Groups {
		switch g.Kind {
		case "total":
			costLabel := "Себестоимость FIFO, ₽"
			if g.UnknownCostUnits > 0 {
				costLabel = "Известная часть FIFO, ₽"
			}
			profit := exportGroupProfit(g, view.SourceGaps)
			summary.rows = [][]any{{"Выручка, ₽", rub(g.Revenue)}, {costLabel, rub(g.Cost)},
				{"Комиссия, ₽", rub(g.Commission)}, {"Логистика, ₽", rub(g.Logistics)}, {"Реклама, ₽", rub(g.Advertising)},
				{"Расходы, ₽", rub(g.Commission + g.Logistics + g.Advertising + g.Unallocated)}, {"Прибыль до налогов, ₽", profit}, {"Валовая выручка, ₽", rub(g.GrossRevenue)}, {"Возвраты выручки, ₽", rub(g.ReturnedRevenue)}}
			margin := "-"
			if g.UnknownCostUnits > 0 {
				margin = "Расчет неполный"
				summary.rows = append(summary.rows, []any{"Операции с неизвестной себестоимостью, шт.", g.UnknownCostUnits})
			} else if g.Revenue != 0 {
				margin = fmt.Sprintf("%.2f%%", 100*float64(g.Profit)/float64(g.Revenue))
			}
			if len(view.SourceGaps) != 0 {
				margin = "Расчет неполный"
				summary.rows = append(summary.rows, []any{"Источники с пропусками", strings.Join(view.SourceGaps, ", ")})
			}
			summary.rows = append(summary.rows, []any{"Маржинальность", margin})
		case "product":
			products.rows = append(products.rows, []any{view.productTitle(g.Name), rub(g.Revenue), rub(g.Cost), exportGroupProfit(g, view.SourceGaps), g.UnknownCostUnits})
		case "channel":
			channels.rows = append(channels.rows, []any{g.Name, rub(g.Revenue), rub(g.Cost), exportGroupProfit(g, view.SourceGaps), g.UnknownCostUnits})
		}
	}
	stock := exportSection{name: "Остатки", headers: []string{"Товар", "Склад", "Количество, шт.", "Известная стоимость, ₽", "Без стоимости, шт."}}
	var qty, value, unknown int64
	for _, s := range view.Stock {
		qty += s.Units
		value += s.Value
		unknown += s.UnknownCostUnits
		stock.rows = append(stock.rows, []any{view.productTitle(s.Product), warehouseName(s.Warehouse), s.Units, rub(s.Value), s.UnknownCostUnits})
	}
	summary.rows = append(summary.rows, []any{"Остаток, шт.", qty}, []any{"Стоимость остатков, ₽", rub(value)})
	if unknown > 0 {
		summary.rows[len(summary.rows)-1][0] = "Известная стоимость остатков, ₽"
		summary.rows = append(summary.rows, []any{"Остаток без стоимости, шт.", unknown})
	}
	return []exportSection{summary, products, channels, stock}
}

func exportMovements(view reportData) (exportSection, exportSection, exportSection) {
	receipts := exportSection{name: "Поступления", headers: []string{"Партия", "Дата", "Товар", "Штук", "Цена, ₽", "Сумма, ₽"}}
	for _, r := range view.Receipts {
		receipts.rows = append(receipts.rows, []any{r.ID, r.Date, view.productTitle(r.Product), r.Units, rub(r.UnitPrice), rub(r.Units * r.UnitPrice)})
	}
	sales := exportSection{name: "Продажи", headers: []string{"№", "Дата", "Площадка", "Товар", "Штук", "Выручка, ₽", "FIFO, ₽", "Комиссия, ₽", "Логистика, ₽", "Реклама, ₽", "Прибыль, ₽"}}
	allocations := exportSection{name: "Списание FIFO", headers: []string{"Продажа", "Партия", "Дата партии", "Товар", "Штук", "Цена, ₽", "Себестоимость, ₽"}}
	for _, s := range view.Sales {
		name := view.productTitle(s.Product)
		sales.rows = append(sales.rows, []any{s.ID, s.Date, s.Channel, name, s.Units, rub(s.Revenue), rub(s.Cost), rub(s.Commission), rub(s.Logistics), rub(s.Advertising), exportProfit(s.Profit, s.UnknownCostUnits)})
		for _, a := range s.Allocations {
			if a.UnknownCost {
				allocations.rows = append(allocations.rows, []any{s.ID, "", "", name, a.Units, "Неизвестна", "Неизвестна"})
				continue
			}
			allocations.rows = append(allocations.rows, []any{s.ID, a.ReceiptID, a.Date, name, a.Units, rub(a.UnitPrice), rub(a.Units * a.UnitPrice)})
		}
	}
	return receipts, sales, allocations
}

func exportExceptions(view reportData, sections []exportSection) []exportSection {
	if len(view.Returns) > 0 {
		returns := exportSection{name: "Возвраты", headers: []string{"Исходная продажа", "Дата", "Площадка", "Товар", "Штук", "Сумма возврата, ₽", "Известный возврат в остатки, ₽", "Влияние на прибыль, ₽", "Без исходного FIFO, шт."}}
		for _, r := range view.Returns {
			returns.rows = append(returns.rows, []any{r.OriginalSaleID, r.Date, r.Channel, view.productTitle(r.Product), r.Units, rub(-r.Revenue), rub(-r.Cost), exportProfit(r.Profit, returnCostGap(r)), r.UnknownCostUnits})
		}
		sections = append(sections, returns)
	}
	if len(view.Charges) > 0 {
		charges := exportSection{name: "Расходы без товара", headers: []string{"Дата", "Площадка", "Причина", "Сумма, ₽"}}
		for _, c := range view.Charges {
			charges.rows = append(charges.rows, []any{c.Date, c.Channel, c.Description, rub(c.OtherExpense)})
		}
		sections = append(sections, charges)
	}
	if len(view.Sources.Status) > 0 {
		s := exportSection{name: "Сверка источников", headers: []string{"Площадка", "Кабинет", "От", "До", "Строк получено", "Ожидалось", "Расхождение, ₽", "Статус"}}
		for _, source := range view.Sources.Status {
			status := "Сверено"
			if !source.Complete {
				status = "Есть пропуск"
			}
			s.rows = append(s.rows, []any{source.Platform, source.Account, source.From, source.To, source.Received, source.Expected, rub(source.Difference), status})
		}
		sections = append(sections, s)
	}
	return sections
}

func warehouseName(id string) string {
	if id == "" || id == "shared" {
		return "Общий склад"
	}
	return id
}

func (v reportData) productTitle(id string) string {
	for _, p := range v.Products {
		if p.ID == id {
			return p.Name
		}
	}
	return id
}

func exportXLSX(sections []exportSection) ([]byte, error) {
	file := excelize.NewFile()
	defer func() { _ = file.Close() }()
	header, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Courier New", Color: "E6E6E6", Bold: true, Size: 11},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"111113"}}})
	if err != nil {
		return nil, err
	}
	normal, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Courier New", Color: "17171A", Size: 11}})
	if err != nil {
		return nil, err
	}
	for i, section := range sections {
		if i == 0 {
			err = file.SetSheetName("Sheet1", section.name)
		} else {
			_, err = file.NewSheet(section.name)
		}
		if err != nil {
			return nil, err
		}
		if err := writeReportSheet(file, section, header, normal, i < 2); err != nil {
			return nil, err
		}
	}
	buf, err := file.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
func writeReportSheet(file *excelize.File, section exportSection, header, normal int, primary bool) error {
	headings := make([]any, len(section.headers))
	for i, value := range section.headers {
		headings[i] = value
	}
	rowData := append([][]any{headings}, section.rows...)
	for i, row := range rowData {
		if err := file.SetSheetRow(section.name, fmt.Sprintf("A%d", i+1), &row); err != nil {
			return err
		}
	}
	last, err := excelize.ColumnNumberToName(len(headings))
	if err != nil {
		return err
	}
	if err := errors.Join(file.SetColWidth(section.name, "A", last, 18), file.SetColWidth(section.name, "A", "A", 26),
		file.SetRowHeight(section.name, 1, 25), file.SetCellStyle(section.name, "A1", last+"1", header)); err != nil {
		return err
	}
	if len(rowData) > 1 {
		if err := file.SetCellStyle(section.name, "A2", fmt.Sprintf("%s%d", last, len(rowData)), normal); err != nil {
			return err
		}
	}
	if primary {
		if err := file.SetColWidth(section.name, "A", "B", 36); err != nil {
			return err
		}
	}
	return nil
}

func rtfText(out *strings.Builder, text string) {
	for _, unit := range utf16.Encode([]rune(text)) {
		switch unit {
		case '\\', '{', '}':
			out.WriteByte('\\')
			out.WriteRune(rune(unit))
		case '\n', '\r':
			out.WriteByte(' ')
		default:
			if unit >= 32 && unit < 127 {
				out.WriteRune(rune(unit))
			} else {
				fmt.Fprintf(out, "\\u%d?", int16(unit))
			}
		}
	}
}

func exportWord(ctx context.Context, sections []exportSection) ([]byte, error) {
	if runtime.GOOS == "windows" {
		return convertWindowsDOC(ctx, sections)
	}
	var out strings.Builder
	out.WriteString(`{\rtf1\ansi\uc1\deff0{\fonttbl{\f0 Courier New;}}{\colortbl;\red23\green23\blue26;\red47\green111\blue208;\red246\green246\blue247;}\paperw11907\paperh16839\margl790\margr790\f0\fs20\cf1
\pard\brdrb\brdrs\brdrw12\brdrcf2\sa180\b\fs34 `)
	rtfText(&out, "DVK · Управленческий отчет")
	out.WriteString(`\b0\fs20\par `)
	for _, section := range sections {
		out.WriteString(`\pard\sb200\sa100\cf2\b\fs24 `)
		rtfText(&out, section.name)
		out.WriteString(`\b0\cf1\fs18\par `)
		if len(section.rows) == 0 {
			rtfText(&out, "Нет операций")
			out.WriteString(`\par `)
			continue
		}
		writeRow := func(row []any, heading bool) {
			out.WriteString(`\trowd\trgaph100`)
			for i := range row {
				fmt.Fprintf(&out, "\\cellx%d", (i+1)*10100/len(row))
			}
			for _, cell := range row {
				out.WriteString(`\pard\intbl `)
				if heading {
					out.WriteString(`\b `)
				}
				rtfText(&out, formatCell(cell))
				if heading {
					out.WriteString(`\b0 `)
				}
				out.WriteString(`\cell `)
			}
			out.WriteString(`\row `)
		}
		headers := make([]any, len(section.headers))
		for i, h := range section.headers {
			headers[i] = h
		}
		writeRow(headers, true)
		for _, row := range section.rows {
			writeRow(row, false)
		}
	}
	out.WriteString("}")
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/textutil", "-convert", "doc", "-format", "rtf", "-stdin", "-stdout")
	cmd.Stdin = strings.NewReader(out.String())
	result, err := cmd.Output()
	if err != nil || !bytes.HasPrefix(result, []byte("\xd0\xcf\x11\xe0")) {
		return nil, fmt.Errorf("%w: DOC", errConverter)
	}
	return result, nil
}

func formatCell(value any) string {
	if n, ok := value.(float64); ok {
		return fmt.Sprintf("%.2f", n)
	}
	return fmt.Sprint(value)
}

type pdfSection struct {
	Name    string     `json:"name"`
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

func pdfHelper() string {
	if override := os.Getenv("DVK_MARKETS_PDF_HELPER"); override != "" {
		return override
	}
	exe, err := os.Executable()
	if err != nil {
		return "kb-extract"
	}
	return filepath.Join(filepath.Dir(exe), "kb-extract")
}

func exportPDF(ctx context.Context, title, subtitle string, sections []exportSection) ([]byte, error) {
	if runtime.GOOS == "windows" {
		return printWindowsReport(ctx, title, subtitle, sections)
	}
	payload := struct {
		Title    string       `json:"title"`
		Subtitle string       `json:"subtitle"`
		Sections []pdfSection `json:"sections"`
	}{Title: title, Subtitle: subtitle}
	for _, section := range sections {
		printable := pdfSection{Name: section.name, Headers: section.headers, Rows: make([][]string, 0, len(section.rows))}
		for _, row := range section.rows {
			values := make([]string, 0, len(row))
			for _, cell := range row {
				values = append(values, formatCell(cell))
			}
			printable.Rows = append(printable.Rows, values)
		}
		payload.Sections = append(payload.Sections, printable)
	}
	input, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, pdfHelper(), "-", "market-pdf")
	cmd.Stdin = bytes.NewReader(input)
	data, err := cmd.Output()
	if err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, fmt.Errorf("%w: PDF", errConverter)
	}
	return data, nil
}
