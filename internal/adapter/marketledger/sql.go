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

var errSQL = errors.New("SQL-отчёт недоступен")

type reportGroup struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Units       int64  `json:"units"`
	Revenue     int64  `json:"revenue"`
	Cost        int64  `json:"cost"`
	Commission  int64  `json:"commission"`
	Logistics   int64  `json:"logistics"`
	Advertising int64  `json:"advertising"`
	Profit      int64  `json:"profit"`
}

func sqlReport(ctx context.Context, sales []domain.MarketSale, channel string) ([]reportGroup, error) {
	var sql strings.Builder
	sql.WriteString(".bail on\nCREATE TABLE sale(product,channel,units,revenue,cost,commission,logistics,advertising);\n")
	for _, sale := range sales {
		if channel != "" && sale.Channel != channel {
			continue
		}
		// Hex literals encode user-supplied strings without SQL syntax.
		fmt.Fprintf(&sql, "INSERT INTO sale VALUES(CAST(X'%s' AS TEXT),CAST(X'%s' AS TEXT),%d,%d,%d,%d,%d,%d);\n",
			hex.EncodeToString([]byte(sale.Product)), hex.EncodeToString([]byte(sale.Channel)), sale.Units, sale.Revenue, sale.Cost, sale.Commission, sale.Logistics, sale.Advertising)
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
