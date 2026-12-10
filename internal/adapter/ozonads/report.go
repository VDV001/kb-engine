package ozonads

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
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
			key := reportColumn(cell)
			cols[key] = i
		}
		promotedSales, cabinetLabels := cols["продажи в продвижении"]
		if cabinetLabels {
			cols["выручка"] = promotedSales
		}
		if i, ok := cols["дрр"]; ok {
			if _, explicit := cols["дрр в продвижении"]; explicit || cabinetLabels {
				// In the interface export "ДРР" beside "ДРР в продвижении" is overall.
				if _, hasOverall := cols["общий дрр"]; !hasOverall {
					cols["общий дрр"] = i
				}
			} else {
				// The historical CPC API report calls the attributed share "ДРР".
				cols["дрр в продвижении"] = i
			}
		}
		if _, ok := cols["sku"]; !ok {
			continue
		}
		for _, key := range []string{"показы", "клики", "расход"} {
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
	if err := parseReportCounts(&row, cells, cols); err != nil {
		return Row{}, err
	}
	if err := parseReportMoney(&row, cells, cols); err != nil {
		return Row{}, err
	}
	for _, field := range []struct {
		name   string
		target **float64
	}{{"дрр в продвижении", &row.ReportedDRR}, {"общий дрр", &row.OverallDRR}} {
		value, err := reportOptionalPercent(cells, cols, field.name)
		if err != nil {
			return Row{}, err
		}
		*field.target = value
	}
	return row, nil
}

func parseReportCounts(row *Row, cells []string, cols map[string]int) error {
	for _, field := range []struct {
		name   string
		target *uint64
	}{{"показы", &row.Impressions}, {"клики", &row.Clicks}} {
		i := cols[field.name]
		if i >= len(cells) {
			return fmt.Errorf("нет значения «%s»", field.name)
		}
		value, err := strconv.ParseUint(grouping.Replace(strings.TrimSpace(cells[i])), 10, 64)
		if err != nil {
			return fmt.Errorf("неверное значение «%s»", field.name)
		}
		*field.target = value
	}
	orders, err := reportOptionalCount(cells, cols, "заказы")
	if err != nil {
		return err
	}
	row.OrdersUnavailable = orders == nil
	if orders != nil {
		row.Orders = *orders
	}
	for _, field := range []struct {
		name   string
		target **uint64
	}{{"в корзину", &row.Carts}, {"продано товаров", &row.SoldUnits},
		{"заказы модели", &row.ModelOrders}, {"продано товаров модели", &row.ModelSoldUnits}} {
		*field.target, err = reportOptionalCount(cells, cols, field.name)
		if err != nil {
			return err
		}
	}
	_, split := cols["продано товаров модели"]
	row.SoldUnits, err = attributedSoldUnits(row.SoldUnits, row.ModelSoldUnits, row.ModelOrders, split)
	return err
}

// Orders and units are different measures. Legacy reports sometimes provide
// model orders but no model unit count.
func attributedSoldUnits(direct, model, modelOrders *uint64, split bool) (*uint64, error) {
	if !split {
		if modelOrders != nil && *modelOrders > 0 {
			return nil, nil
		}
		return direct, nil
	}
	if direct == nil || model == nil {
		return nil, nil
	}
	if *direct > math.MaxUint64-*model {
		return nil, errors.New("итог «продано товаров» вне диапазона")
	}
	return new(*direct + *model), nil
}

func parseReportMoney(row *Row, cells []string, cols map[string]int) error {
	spend, err := reportOptionalMoney(cells, cols, "расход")
	if err != nil {
		return err
	}
	if spend == nil {
		return errors.New("нет значения «расход»")
	}
	row.Spend = *spend
	sales, err := reportOptionalMoney(cells, cols, "выручка")
	if err != nil {
		return err
	}
	row.ModelSales, err = reportOptionalMoney(cells, cols, "выручка с заказов модели")
	if err != nil {
		return err
	}
	if _, split := cols["выручка с заказов модели"]; split {
		sales, err = attributedSales(sales, row.ModelSales)
		if err != nil {
			return err
		}
	} else if (row.ModelSoldUnits != nil && *row.ModelSoldUnits > 0) || (row.ModelOrders != nil && *row.ModelOrders > 0) {
		// Where the report exposes a separate model count, the direct sales
		// amount cannot be used as the total for the combined units.
		sales = nil
	}
	row.SalesUnavailable = sales == nil
	if sales != nil {
		row.Sales = *sales
	}
	if row.OverallSales, err = reportOptionalMoney(cells, cols, "заказано на сумму"); err != nil {
		return err
	}
	return nil
}

func attributedSales(direct, model *domain.Money) (*domain.Money, error) {
	if direct == nil || model == nil {
		return nil, nil
	}
	a, b := direct.Kopecks(), model.Kopecks()
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b {
		return nil, errors.New("итог «продажи в продвижении» вне диапазона")
	}
	return new(direct.Add(*model)), nil
}

// reportColumn keeps direct and model columns separate so only amounts
// of the same kind are added when building the campaign view.
func reportColumn(cell string) string {
	label := strings.Join(strings.Fields(strings.ToLower(cell)), " ")
	key, unit, _ := strings.Cut(label, ",")
	key = strings.TrimSpace(key)
	unit = strings.TrimSpace(unit)
	switch key {
	case "продажи", "заказы":
		switch unit {
		case "шт.", "шт", "штук":
			if key == "продажи" {
				return "продано товаров"
			}
			return "заказы"
		case "₽", "р", "р.", "руб", "руб.", "рублей", "₽, с ндс":
			return "выручка"
		}
		if key == "продажи" {
			return "выручка"
		}
	case "заказы (шт.)", "заказы (шт)", "заказы в штуках", "заказы товара", "количество заказов":
		return "заказы"
	case "заказано товаров", "продажи (шт.)", "продажи в штуках", "продано товаров (шт.)":
		return "продано товаров"
	case "продажи в продвижении с заказов модели", "продажи с заказов модели":
		return "выручка с заказов модели"
	case "сумма заказов", "заказы в рублях":
		return "выручка"
	case "корзины", "добавление в корзину", "добавления в корзину", "добавлено в корзину", "добавления товара в корзину":
		return "в корзину"
	}
	return strings.TrimSpace(key)
}

func reportCell(cells []string, cols map[string]int, name string) string {
	if i, ok := cols[name]; ok && i < len(cells) {
		raw := strings.TrimSpace(cells[i])
		if raw != "—" && raw != "-" {
			return raw
		}
	}
	return ""
}

func reportOptionalCount(cells []string, cols map[string]int, name string) (*uint64, error) {
	raw := reportCell(cells, cols, name)
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.ParseUint(grouping.Replace(raw), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("неверное значение «%s»", name)
	}
	return new(value), nil
}

func reportOptionalMoney(cells []string, cols map[string]int, name string) (*domain.Money, error) {
	raw := reportCell(cells, cols, name)
	if raw == "" {
		return nil, nil
	}
	value, err := domain.ParseMoney(raw)
	if err != nil {
		return nil, fmt.Errorf("неверное значение «%s»", name)
	}
	return new(value), nil
}

func reportOptionalPercent(cells []string, cols map[string]int, name string) (*float64, error) {
	raw := reportCell(cells, cols, name)
	if raw == "" {
		return nil, nil
	}
	number := strings.ReplaceAll(grouping.Replace(strings.TrimSuffix(raw, "%")), ",", ".")
	value, err := strconv.ParseFloat(number, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return nil, fmt.Errorf("неверное значение «%s»", name)
	}
	return new(value), nil
}
