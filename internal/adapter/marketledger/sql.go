package marketledger

import (
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

//go:embed report.sql
var reportSQL string

var errSQL = errors.New("SQL-отчет недоступен")

type reportGroup struct {
	Unallocated      int64  `json:"unallocated"`
	Kind             string `json:"kind"`
	Name             string `json:"name"`
	Units            int64  `json:"units"`
	SoldUnits        int64  `json:"soldUnits"`
	ReturnedUnits    int64  `json:"returnedUnits"`
	GrossRevenue     int64  `json:"grossRevenue"`
	ReturnedRevenue  int64  `json:"returnedRevenue"`
	Revenue          int64  `json:"revenue"`
	Cost             int64  `json:"cost"`
	UnknownCostUnits int64  `json:"unknownCostUnits,omitzero"`
	Commission       int64  `json:"commission"`
	Logistics        int64  `json:"logistics"`
	Advertising      int64  `json:"advertising"`
	Profit           int64  `json:"profit"`
}

func sqlReport(ctx context.Context, view domain.MarketLedger, channel string) ([]reportGroup, error) {
	var sql strings.Builder
	sql.WriteString(".bail on\nCREATE TABLE sale(product,channel,units,sold_units,returned_units,gross_revenue,returned_revenue,revenue,cost,commission,logistics,advertising,unallocated,unknown_cost_units);\n")
	appendRow := func(product, platform string, units, sold, returned, gross, refund, net, cost, commission, logistics, advertising, unallocated, unknownCostUnits int64) {
		if channel != "" && platform != channel {
			return
		}
		// Hex literals encode user-supplied strings without SQL syntax.
		fmt.Fprintf(&sql, "INSERT INTO sale VALUES(CAST(X'%s' AS TEXT),CAST(X'%s' AS TEXT),%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d);\n",
			hex.EncodeToString([]byte(product)), hex.EncodeToString([]byte(platform)), units, sold, returned, gross, refund, net, cost, commission, logistics, advertising, unallocated, unknownCostUnits)
	}
	for _, sale := range view.Sales {
		appendRow(sale.Product, sale.Channel, sale.Units, sale.Units, 0, sale.Revenue, 0, sale.Revenue, sale.Cost, sale.Commission, sale.Logistics, sale.Advertising, 0, sale.UnknownCostUnits)
	}
	for _, r := range view.Returns {
		appendRow(r.Product, r.Channel, -r.Units, 0, r.Units, 0, -r.Revenue, r.Revenue, r.Cost, 0, 0, 0, 0, returnCostGap(r))
	}
	for _, c := range view.Charges {
		appendRow("", c.Channel, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, c.OtherExpense, 0)
	}
	sql.WriteString(reportSQL)
	cmd := exec.CommandContext(ctx, "sqlite3", "-batch", "-bail", "-init", os.DevNull, "-json", ":memory:")
	cmd.Stdin = strings.NewReader(sql.String())
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errSQL, err)
	}
	var groups []reportGroup
	if err := json.Unmarshal(out, &groups); err != nil {
		return nil, err
	}
	return groups, nil
}
