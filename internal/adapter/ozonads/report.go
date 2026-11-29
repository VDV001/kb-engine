package ozonads

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/daniil/kb-engine/internal/domain"
)

func parseCSV(data []byte) ([]Row, error) {
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	var source io.Reader = bytes.NewReader(data)
	if !utf8.Valid(data) {
		source = charmap.Windows1251.NewDecoder().Reader(source)
	}
	r := csvReader(source)
	columns, err := reportColumns(r)
	if err != nil {
		return nil, err
	}

	rows := []Row{}
	for line := 1; ; line++ {
		cells, err := readReportRecord(r)
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, fmt.Errorf("не удалось прочитать строку отчёта Ozon %d: %w", line, err)
		}
		if len(cells) == 0 || columns["sku"] >= len(cells) {
			continue
		}
		sku := strings.TrimSpace(cells[columns["sku"]])
		switch strings.ToLower(sku) {
		case "", "всего", "итого", "bcero": // ASCII «Bcero» в опубликованном примере Ozon.
			continue
		}
		row, err := parseRow(sku, cells, columns)
		if err != nil {
			return nil, fmt.Errorf("строка рекламного отчёта Ozon %d: %w", line, err)
		}
		rows = append(rows, row)
	}
}

func csvReader(source io.Reader) *csv.Reader {
	r := csv.NewReader(source)
	r.Comma, r.FieldsPerRecord, r.TrimLeadingSpace = ';', -1, true
	return r
}

func readReportRecord(r *csv.Reader) ([]string, error) {
	row, err := r.Read()
	if err == nil && len(row) == 1 && strings.Contains(row[0], ";") {
		// The report distributed in the Ozon documentation quotes each entire row.
		return csvReader(strings.NewReader(row[0])).Read()
	}
	return row, err
}

func reportColumns(r *csv.Reader) (map[string]int, error) {
	for {
		cells, err := readReportRecord(r)
		if err != nil {
			return nil, errors.New("в рекламном отчёте Ozon нет таблицы SKU")
		}
		cols := make(map[string]int, len(cells))
		for i, cell := range cells {
			key, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(cell)), ",")
			if key == "продажи" { // «Продажи» в приложенном к документации CSV, «Выручка» в примере метода.
				key = "выручка"
			}
			cols[key] = i
		}
		if _, ok := cols["sku"]; !ok {
			continue
		}
		for _, key := range []string{"показы", "клики", "расход", "заказы", "выручка"} {
			if _, ok := cols[key]; !ok {
				return nil, fmt.Errorf("в рекламном отчёте Ozon нет колонки «%s»", key)
			}
		}
		return cols, nil
	}
}

var grouping = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "")

func parseRow(sku string, cells []string, cols map[string]int) (Row, error) {
	if !validID(sku) {
		return Row{}, errors.New("неверный SKU")
	}
	row := Row{SKU: sku}
	for _, field := range []struct {
		name   string
		target *uint64
	}{{"показы", &row.Impressions}, {"клики", &row.Clicks}, {"заказы", &row.Orders}} {
		i := cols[field.name]
		if i >= len(cells) {
			return Row{}, fmt.Errorf("нет значения «%s»", field.name)
		}
		value, err := strconv.ParseUint(grouping.Replace(strings.TrimSpace(cells[i])), 10, 64)
		if err != nil {
			return Row{}, fmt.Errorf("неверное значение «%s»", field.name)
		}
		*field.target = value
	}
	for _, field := range []struct {
		name   string
		target *domain.Money
	}{{"расход", &row.Spend}, {"выручка", &row.Sales}} {
		i := cols[field.name]
		if i >= len(cells) {
			return Row{}, fmt.Errorf("нет значения «%s»", field.name)
		}
		value, err := domain.ParseMoney(cells[i])
		if err != nil {
			return Row{}, fmt.Errorf("неверное значение «%s»", field.name)
		}
		*field.target = value
	}
	return row, nil
}
