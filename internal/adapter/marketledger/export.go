package marketledger

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

var (
	errReportChanged = errors.New("Данные изменились. Обновите отчет перед сохранением.")
	errFormat        = errors.New("выберите PDF, XLSX, DOCX или DOC")
	errConverter     = errors.New("конвертер отчета недоступен. На macOS требуются системные textutil и cupsfilter")
)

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
		data, err = exportPDF(ctx, sections)
	case "docx":
		data, err = exportDOCX(sections)
	case "doc":
		data, err = exportWord(ctx, sections)
	}
	if err != nil {
		return ExportFile{}, err
	}
	return ExportFile{Name: "DVK-Markets." + format, Type: mime, Data: data}, nil
}

func rub(cents int64) float64 { return float64(cents) / 100 }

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
	summary := exportSection{name: "Показатели", headers: []string{"Показатель", "Значение"}}
	products := exportSection{name: "По товарам", headers: []string{"Товар", "Выручка, ₽", "FIFO, ₽", "Прибыль, ₽"}}
	channels := exportSection{name: "По площадкам", headers: []string{"Площадка", "Выручка, ₽", "FIFO, ₽", "Прибыль, ₽"}}
	for _, g := range view.Groups {
		switch g.Kind {
		case "total":
			summary.rows = [][]any{{"Выручка, ₽", rub(g.Revenue)}, {"Себестоимость FIFO, ₽", rub(g.Cost)},
				{"Комиссия, ₽", rub(g.Commission)}, {"Логистика, ₽", rub(g.Logistics)}, {"Реклама, ₽", rub(g.Advertising)},
				{"Расходы, ₽", rub(g.Commission + g.Logistics + g.Advertising + g.Unallocated)}, {"Прибыль до налогов, ₽", rub(g.Profit)}, {"Валовая выручка, ₽", rub(g.GrossRevenue)}, {"Возвраты выручки, ₽", rub(g.ReturnedRevenue)}}
			margin := "—"
			if g.Revenue != 0 {
				margin = fmt.Sprintf("%.2f%%", 100*float64(g.Profit)/float64(g.Revenue))
			}
			summary.rows = append(summary.rows, []any{"Маржинальность", margin})
		case "product":
			products.rows = append(products.rows, []any{view.productTitle(g.Name), rub(g.Revenue), rub(g.Cost), rub(g.Profit)})
		case "channel":
			channels.rows = append(channels.rows, []any{g.Name, rub(g.Revenue), rub(g.Cost), rub(g.Profit)})
		}
	}
	stock := exportSection{name: "Остатки", headers: []string{"Товар", "Склад", "Количество, шт.", "Стоимость, ₽"}}
	var qty, value int64
	for _, s := range view.Stock {
		qty += s.Units
		value += s.Value
		stock.rows = append(stock.rows, []any{view.productTitle(s.Product), warehouseName(s.Warehouse), s.Units, rub(s.Value)})
	}
	summary.rows = append(summary.rows, []any{"Остаток, шт.", qty}, []any{"Стоимость остатков, ₽", rub(value)})
	receipts := exportSection{name: "Поступления", headers: []string{"Партия", "Дата", "Товар", "Штук", "Цена, ₽", "Сумма, ₽"}}
	for _, r := range view.Receipts {
		receipts.rows = append(receipts.rows, []any{r.ID, r.Date, view.productTitle(r.Product), r.Units, rub(r.UnitPrice), rub(r.Units * r.UnitPrice)})
	}
	sales := exportSection{name: "Продажи", headers: []string{"№", "Дата", "Площадка", "Товар", "Штук", "Выручка, ₽", "FIFO, ₽", "Комиссия, ₽", "Логистика, ₽", "Реклама, ₽", "Прибыль, ₽"}}
	allocations := exportSection{name: "Списание FIFO", headers: []string{"Продажа", "Партия", "Дата партии", "Товар", "Штук", "Цена, ₽", "Себестоимость, ₽"}}
	for _, s := range view.Sales {
		name := view.productTitle(s.Product)
		sales.rows = append(sales.rows, []any{s.ID, s.Date, s.Channel, name, s.Units, rub(s.Revenue), rub(s.Cost), rub(s.Commission), rub(s.Logistics), rub(s.Advertising), rub(s.Profit)})
		for _, a := range s.Allocations {
			allocations.rows = append(allocations.rows, []any{s.ID, a.ReceiptID, a.Date, name, a.Units, rub(a.UnitPrice), rub(a.Units * a.UnitPrice)})
		}
	}
	sections := []exportSection{meta, summary, products, channels, stock, receipts, sales, allocations}
	if len(view.Returns) > 0 {
		returns := exportSection{name: "Возвраты", headers: []string{"Исходная продажа", "Дата", "Площадка", "Товар", "Штук", "Сумма возврата, ₽", "Возвращено в остатки, ₽", "Влияние на прибыль, ₽"}}
		for _, r := range view.Returns {
			returns.rows = append(returns.rows, []any{r.OriginalSaleID, r.Date, r.Channel, view.productTitle(r.Product), r.Units, rub(-r.Revenue), rub(-r.Cost), rub(r.Profit)})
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
	header, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Arial", Color: "FFFFFF", Bold: true, Size: 11},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"304F70"}}})
	if err != nil {
		return nil, err
	}
	normal, err := file.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Arial", Size: 11}})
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
		headings := make([]any, len(section.headers))
		for i, value := range section.headers {
			headings[i] = value
		}
		rowData := append([][]any{headings}, section.rows...)
		for i, row := range rowData {
			if err := file.SetSheetRow(section.name, fmt.Sprintf("A%d", i+1), &row); err != nil {
				return nil, err
			}
		}
		last, err := excelize.ColumnNumberToName(len(headings))
		if err != nil {
			return nil, err
		}
		if err := errors.Join(file.SetColWidth(section.name, "A", last, 18), file.SetColWidth(section.name, "A", "A", 26),
			file.SetCellStyle(section.name, "A1", last+"1", header)); err != nil {
			return nil, err
		}
		if len(rowData) > 1 {
			if err := file.SetCellStyle(section.name, "A2", fmt.Sprintf("%s%d", last, len(rowData)), normal); err != nil {
				return nil, err
			}
		}
		if i < 2 {
			if err := file.SetColWidth(section.name, "A", "B", 36); err != nil {
				return nil, err
			}
		}
	}
	buf, err := file.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
	var out strings.Builder
	out.WriteString(`{\rtf1\ansi\uc1\deff0{\fonttbl{\f0 Arial;}}\paperw11907\paperh16839\margl790\margr790\f0\fs20
\b\fs34 `)
	rtfText(&out, "DVK · Управленческий отчет")
	out.WriteString(`\b0\fs20\par `)
	for _, section := range sections {
		out.WriteString(`\pard\sb200\sa100\b\fs24 `)
		rtfText(&out, section.name)
		out.WriteString(`\b0\fs18\par `)
		if len(section.rows) == 0 {
			rtfText(&out, "Нет операций")
			out.WriteString(`\par `)
			continue
		}
		writeRow := func(row []any, heading bool) {
			out.WriteString(`\trowd\trgaph60`)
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

func exportPDF(ctx context.Context, sections []exportSection) ([]byte, error) {
	var content bytes.Buffer
	content.WriteString("DVK · Управленческий отчет\n")
	for _, section := range sections {
		fmt.Fprintf(&content, "\n%s\n", section.name)
		if len(section.rows) == 0 {
			content.WriteString("Нет операций\n")
			continue
		}
		for _, row := range section.rows {
			if len(row) == 2 {
				fmt.Fprintf(&content, "%s: %s\n", formatCell(row[0]), formatCell(row[1]))
				continue
			}
			for i, cell := range row {
				fmt.Fprintf(&content, "  %s: %s\n", section.headers[i], formatCell(cell))
			}
			content.WriteByte('\n')
		}
	}
	dir, err := os.MkdirTemp("", "dvk-export-")
	if err != nil {
		return nil, err
	}
	input := filepath.Join(dir, "DVK-Markets.txt")
	defer os.Remove(dir)
	defer os.Remove(input)
	if err := os.WriteFile(input, content.Bytes(), 0600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/sbin/cupsfilter", "-m", "application/pdf", "-t", "DVK Markets", input).Output()
	if err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, fmt.Errorf("%w: PDF", errConverter)
	}
	return data, nil
}
