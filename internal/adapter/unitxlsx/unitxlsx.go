// Package unitxlsx writes the displayed unit economics scenario to Excel.
package unitxlsx

import (
	"errors"
	"io"

	"github.com/xuri/excelize/v2"
)

const sheet = "Юнит-экономика"

// Row is one labeled input, result or piece of context in the workbook.
type Row struct {
	Label string
	Value any
	Unit  string
	Note  string
}

// Write writes one worksheet. String cells, including product names, stay
// literal text. The caller supplies numbers only for validated quantities.
func Write(w io.Writer, rows []Row) (err error) {
	book := excelize.NewFile()
	defer func() { err = errors.Join(err, book.Close()) }()
	if err := book.SetSheetName("Sheet1", sheet); err != nil {
		return err
	}
	head := []any{"Показатель", "Значение", "Единица", "Основание"}
	if err := book.SetSheetRow(sheet, "A1", &head); err != nil {
		return err
	}
	for i, row := range rows {
		address, err := excelize.CoordinatesToCellName(1, i+2)
		if err != nil {
			return err
		}
		cells := []any{row.Label, row.Value, row.Unit, row.Note}
		if err := book.SetSheetRow(sheet, address, &cells); err != nil {
			return err
		}
	}
	for _, column := range []struct {
		name  string
		width float64
	}{{"A", 25}, {"B", 27}, {"C", 15}, {"D", 65}} {
		if err := book.SetColWidth(sheet, column.name, column.name, column.width); err != nil {
			return err
		}
	}
	if err := book.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	return book.Write(w)
}
