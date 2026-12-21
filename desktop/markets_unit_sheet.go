package main

import (
	"github.com/daniil/kb-engine/internal/adapter/tablefile"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// MarketsUnitSheet reads one product from a user-selected price export without saving costs.
func (a *App) MarketsUnitSheet(article, sku string) (markets.UnitSheet, error) {
	path, err := a.MarketsPickFileTitled("Цены на товары Ozon · выберите XLSX или CSV")
	if err != nil || path == "" {
		return markets.UnitSheet{}, err
	}
	return readUnitPriceFile(path, article, sku)
}

func readUnitPriceFile(path, article, sku string) (markets.UnitSheet, error) {
	rows, err := tablefile.ReadPreferSheet(path, "Товары и цены")
	if err != nil {
		return markets.UnitSheet{}, err
	}
	return markets.ReadUnitSheet(rows, article, sku)
}
