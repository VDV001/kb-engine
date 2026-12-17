package marketledger

import (
	"cmp"
	"context"
	"maps"
	"os/exec"
	"runtime"
	"slices"

	"github.com/daniil/kb-engine/internal/domain"
)

func aggregateReport(ctx context.Context, view domain.MarketLedger) ([]reportGroup, error) {
	// Windows installers need no external SQLite executable. The portable
	// projection is compared to the same SQLite query in the report tests.
	if runtime.GOOS == "windows" {
		return portableReport(view), nil
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return portableReport(view), nil
	}
	return sqlReport(ctx, view, "")
}

type reportKey struct{ kind, name string }

func portableReport(view domain.MarketLedger) []reportGroup {
	total := reportKey{kind: "total"}
	groups := map[reportKey]reportGroup{total: {Kind: total.kind}}
	add := func(key reportKey, row reportGroup) {
		g := groups[key]
		g.Kind, g.Name = key.kind, key.name
		g.Units += row.Units
		g.SoldUnits += row.SoldUnits
		g.ReturnedUnits += row.ReturnedUnits
		g.GrossRevenue += row.GrossRevenue
		g.ReturnedRevenue += row.ReturnedRevenue
		g.Revenue += row.Revenue
		g.Cost += row.Cost
		g.UnknownCostUnits += row.UnknownCostUnits
		g.Commission += row.Commission
		g.Logistics += row.Logistics
		g.Advertising += row.Advertising
		g.Unallocated += row.Unallocated
		g.Profit += row.Profit
		groups[key] = g
	}
	group := func(product, channel string, row reportGroup) {
		add(total, row)
		if product != "" {
			add(reportKey{"product", product}, row)
		}
		add(reportKey{"channel", channel}, row)
	}
	for _, s := range view.Sales {
		group(s.Product, s.Channel, reportGroup{Units: s.Units, SoldUnits: s.Units, GrossRevenue: s.Revenue, Revenue: s.Revenue,
			Cost: s.Cost, UnknownCostUnits: s.UnknownCostUnits, Commission: s.Commission, Logistics: s.Logistics, Advertising: s.Advertising, Profit: s.Profit})
	}
	for _, r := range view.Returns {
		group(r.Product, r.Channel, reportGroup{Units: -r.Units, ReturnedUnits: r.Units, ReturnedRevenue: -r.Revenue, Revenue: r.Revenue, Cost: r.Cost, UnknownCostUnits: returnCostGap(r), Profit: r.Profit})
	}
	for _, c := range view.Charges {
		group("", c.Channel, reportGroup{Unallocated: c.OtherExpense, Profit: -c.OtherExpense})
	}
	out := slices.Collect(maps.Values(groups))
	slices.SortFunc(out, func(a, b reportGroup) int { return cmp.Or(cmp.Compare(b.Kind, a.Kind), cmp.Compare(a.Name, b.Name)) })
	return out
}

func returnCostGap(r domain.MarketReturn) int64 {
	if r.RestockDisposition == "sellable" {
		return r.UnknownCostUnits
	}
	return 0
}
