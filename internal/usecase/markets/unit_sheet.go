package markets

import (
	"errors"
	"strings"
)

// UnitSheet contains only the selected offer's values, in rubles with two decimal places.
type UnitSheet struct {
	RealizationPrice bool   `json:"realizationPrice,omitzero"`
	Cost             string `json:"cost"`
	SitePrice        string `json:"sitePrice"`
}

func unitColumn(name string) string {
	key := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(name))), " ")
	for _, suffix := range []string{", руб.", ", руб", ", ₽", " (руб.)", " (₽)", " ₽"} {
		key = strings.TrimSuffix(key, suffix)
	}
	switch key {
	case "артикул продавца", "артикул", "offer_id":
		return "article"
	case "sku", "ozon sku", "sku ozon":
		return "sku"
	case "себестоимость", "себестоимость товара":
		return "cost"
	case "цена реализации":
		return "realization"
	case "цена для покупателя в россии", "цена для покупателя":
		return "buyer"
	}
	return ""
}

func unitColumns(header []string) (map[string]int, error) {
	cols := map[string]int{}
	for index, name := range header {
		key := unitColumn(name)
		if key == "" {
			continue
		}
		if key == "realization" {
			key = "buyer"
		}
		if _, ok := cols[key]; ok {
			return nil, errors.New("неоднозначные колонки цены или товара. Оставьте по одной колонке каждого вида")
		}
		cols[key] = index
	}
	return cols, nil
}

func unitValue(row []string, cols map[string]int, key string) string {
	index, ok := cols[key]
	if !ok {
		return ""
	}
	return strings.TrimSpace(cell(row, index))
}

func unitSheetMoney(row []string, cols map[string]int, key string) (string, error) {
	raw := unitValue(row, cols, key)
	if raw == "" || raw == "—" || raw == "-" {
		return "", nil
	}
	m, err := costOf("товар", raw, true)
	if err != "" || key == "buyer" && m.IsZero() {
		return "", errors.New("проверьте цену покупателя и себестоимость. Нужны суммы в рублях")
	}
	return m.String(), nil
}

func findUnitRow(rows [][]string, cols map[string]int, article, sku string) ([]string, error) {
	var found []string
	for _, row := range rows {
		if unitValue(row, cols, "article") != article {
			continue
		}
		if _, ok := cols["sku"]; ok && (sku == "" || unitValue(row, cols, "sku") != sku) {
			continue
		}
		if found != nil {
			return nil, errors.New("найдено несколько строк товара. Оставьте одну строку выбранного SKU")
		}
		found = row
	}
	if found == nil {
		return nil, errors.New("в выгрузке нет строки с этим артикулом продавца и SKU")
	}
	return found, nil
}

// ReadUnitSheet matches a seller's price export by exact article plus SKU when present.
// A seller price, discount, or crossed-out price must never become the buyer price.
func ReadUnitSheet(rows [][]string, article, sku string) (UnitSheet, error) {
	article = strings.TrimSpace(article)
	if article == "" {
		return UnitSheet{}, ErrNoArticle
	}
	for i, header := range rows {
		cols, err := unitColumns(header)
		if err != nil {
			return UnitSheet{}, err
		}
		if _, ok := cols["article"]; !ok {
			continue
		}
		_, cost := cols["cost"]
		_, buyer := cols["buyer"]
		if !cost && !buyer {
			continue
		}
		row, err := findUnitRow(rows[i+1:], cols, article, strings.TrimSpace(sku))
		if err != nil {
			return UnitSheet{}, err
		}
		return parseUnitPrices(header, row, cols)
	}
	return UnitSheet{}, errors.New("нужны колонки «Артикул продавца» и одно из полей «Себестоимость», «Цена для покупателя в России», «Цена реализации»")
}

func parseUnitPrices(header, row []string, cols map[string]int) (UnitSheet, error) {
	var out UnitSheet
	var err error
	out.Cost, err = unitSheetMoney(row, cols, "cost")
	if err != nil {
		return UnitSheet{}, err
	}
	out.SitePrice, err = unitSheetMoney(row, cols, "buyer")
	if err != nil {
		return UnitSheet{}, err
	}
	if out.Cost == "" && out.SitePrice == "" {
		return UnitSheet{}, errors.New("для товара обе суммы пусты")
	}
	out.RealizationPrice = out.SitePrice != "" && unitColumn(header[cols["buyer"]]) == "realization"
	return out, nil
}
