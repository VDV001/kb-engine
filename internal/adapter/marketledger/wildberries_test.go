package marketledger

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

func TestWBStatementExactMoneyAndRevisions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	d := NewDesk(path)
	checked := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	from, to := "2026-12-07", "2026-12-13"
	rows := []usecase.WBFinanceInput{
		{ReportID: "1", RowID: "1", SKU: "A", DocType: "Продажа", Kind: "Продажа", Quantity: 1, Fields: map[string]string{"retailAmount": "1000", "forPay": "800", "vw": "166.67", "vwNds": "33.33", "deliveryService": "70"}},
		{ReportID: "1", RowID: "2", SKU: "B", DocType: "Продажа", Kind: "Продажа", Quantity: 1, Fields: map[string]string{"retailAmount": "500", "forPay": "450", "vw": "40", "vwNds": "8", "deliveryService": "30", "cashbackAmount": "3", "cashbackCommissionChange": "2"}},
		{ReportID: "1", RowID: "3", SKU: "A", DocType: "Возврат", Kind: "Возврат", Quantity: 1, Fields: map[string]string{"retailAmount": "1000", "forPay": "800", "vw": "166.67", "vwNds": "33.33", "deliveryService": "40"}},
		{ReportID: "1", RowID: "4", Kind: "Расходы", Fields: map[string]string{"paidStorage": "20", "paidAcceptance": "10", "penalty": "5", "deduction": "10", "additionalPayment": "-7", "paymentSchedule": "1"}},
	}
	control := []usecase.WBFinanceControl{{ReportID: "1", ForPay: "450.00", BankPayment: "266.00", Revenue: "500.00"}}
	save := func(d *Desk, account string, at time.Time, rows []usecase.WBFinanceInput, c []usecase.WBFinanceControl) usecase.WBStatement {
		t.Helper()
		view, err := d.ReplaceWBStatement(account, from, to, at, rows, c)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first := save(d, "a", checked, rows, control)
	want := usecase.WBFinanceTotals{Revenue: "500.00", Commission: "48.00", Logistics: "140.00", ForPay: "450.00", Other: "44.00", BankPayment: "266.00"}
	if !first.Confirmed || first.Totals != want || len(first.Rows) != 4 {
		t.Fatalf("first: %+v", first)
	}
	if len(first.Products) != 3 || first.Products[0].SKU != "" || first.Products[0].BankPayment != "-39.00" || first.Products[1].NetUnits != 0 || first.Products[1].PerUnit != "" || first.Products[2].SKU != "B" || first.Products[2].PerUnit != "415.00" {
		t.Fatalf("unit economics and unallocated costs: %+v", first.Products)
	}
	if second := save(d, "a", checked.Add(time.Hour), rows, control); second.Totals != want || len(second.Changes) != 0 {
		t.Fatalf("repeat: %+v", second)
	}
	if _, err := d.ReplaceWBStatement("a", from, to, checked.Add(2*time.Hour), rows[:3], control); !errors.Is(err, usecase.ErrWBReconciliation) {
		t.Fatalf("missing row: %v", err)
	}
	reopened := NewDesk(path)
	if previous, err := reopened.WBStatement("a", from, to); err != nil || previous.Totals != want || len(previous.Rows) != 4 {
		t.Fatalf("lost confirmed data: %+v %v", previous, err)
	}
	// Expense corrected by exactly a kopeck; a different cabinet remains isolated.
	rows[3].Fields["paidStorage"] = "20.01"
	newControl := []usecase.WBFinanceControl{{ReportID: "1", ForPay: "450", BankPayment: "265.99", Revenue: "500.00"}}
	revised := save(reopened, "a", checked.Add(3*time.Hour), rows, newControl)
	if revised.Totals.BankPayment != "265.99" || len(revised.Changes) != 1 || revised.Changes[0].ID != "1:4" {
		t.Fatalf("revision: %+v", revised)
	}
	empty := save(reopened, "b", checked, nil, nil)
	if !empty.Confirmed || empty.Totals.BankPayment != "0.00" {
		t.Fatalf("empty: %+v", empty)
	}
	if view, err := reopened.WBStatement("a", from, to); err != nil || view.Totals.BankPayment != "265.99" {
		t.Fatalf("isolation: %+v %v", view, err)
	}
}

func TestWBStatementExactControlsAndSignedAdjustments(t *testing.T) {
	d := NewDesk(filepath.Join(t.TempDir(), "ledger.json"))
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	const from, to = "2026-12-07", "2026-12-13"
	rows := []usecase.WBFinanceInput{
		{ReportID: "1", RowID: "1", SKU: "A", DocType: "Продажа", Kind: "Продажа", Quantity: 1, Fields: map[string]string{"retailAmount": "10", "forPay": "8.003", "cashbackAmount": "0.1", "cashbackDiscount": "5"}},
		{ReportID: "1", RowID: "2", SKU: "A", DocType: "Возврат", Kind: "Возврат", Quantity: 1, Fields: map[string]string{"retailAmount": "2", "forPay": "-1.002", "cashbackAmount": "0.03", "cashbackCommissionChange": "-0.01"}},
		{ReportID: "1", RowID: "3", Kind: "Расходы", Fields: map[string]string{"paymentSchedule": "-0.002", "additionalPayment": "-0.1", "deliveryService": "0.5"}},
	}
	control := usecase.WBFinanceControl{ReportID: "1", Revenue: "8", ForPay: "9.005", BankPayment: "8.527"}
	first, err := d.ReplaceWBStatement("a", from, to, at, rows, []usecase.WBFinanceControl{control})
	if err != nil || !first.Confirmed || first.Rows[1].ForPay != "1.00" || first.Totals.BankPayment != "8.53" {
		t.Fatalf("signed adjustments: %+v %v", first, err)
	}
	for _, tc := range []struct {
		name    string
		control usecase.WBFinanceControl
	}{
		{"revenue", usecase.WBFinanceControl{ReportID: "1", Revenue: "8.001", ForPay: "9.005", BankPayment: "8.527"}},
		{"forPay", usecase.WBFinanceControl{ReportID: "1", Revenue: "8", ForPay: "9.006", BankPayment: "8.527"}},
		{"bankPayment", usecase.WBFinanceControl{ReportID: "1", Revenue: "8", ForPay: "9.005", BankPayment: "8.528"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := d.ReplaceWBStatement("a", from, to, at.Add(time.Hour), rows, []usecase.WBFinanceControl{tc.control}); !errors.Is(err, usecase.ErrWBReconciliation) {
				t.Fatalf("sub-cent discrepancy accepted: %v", err)
			}
		})
	}
	for _, tc := range []struct{ field, value string }{
		{"unknownMoney", "1"}, {"customerName", "synthetic-invalid"}, {"acquiringFee", "synthetic-invalid"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			rows[0].Fields[tc.field] = tc.value
			defer delete(rows[0].Fields, tc.field)
			if _, err := d.ReplaceWBStatement("a", from, to, at.Add(time.Hour), rows, []usecase.WBFinanceControl{control}); !errors.Is(err, usecase.ErrWBReconciliation) {
				t.Fatalf("invalid field accepted: %v", err)
			}
		})
	}
	if _, err := d.ReplaceWBStatement("a", from, to, at.Add(time.Hour), rows, []usecase.WBFinanceControl{control, control}); !errors.Is(err, usecase.ErrWBReconciliation) {
		t.Fatalf("duplicate controls accepted: %v", err)
	}
	if actual, err := d.WBStatement("a", from, to); err != nil || actual.CheckedAt != first.CheckedAt || actual.Totals != first.Totals {
		t.Fatalf("invalid refresh replaced the snapshot: %+v %v", actual, err)
	}
}

func TestWBStatementVersionAndMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	d := NewDesk(path)
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	const from, to = "2026-12-07", "2026-12-13"
	rows := []usecase.WBFinanceInput{{ReportID: "1", RowID: "1", SKU: "A", Article: "old", OrderDate: from}}
	controls := []usecase.WBFinanceControl{{ReportID: "1", Revenue: "0", ForPay: "0", BankPayment: "0"}}
	save := func(at time.Time) usecase.WBStatement {
		t.Helper()
		view, err := d.ReplaceWBStatement("a", from, to, at, rows, controls)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first := save(at)
	rows[0].Article = "new"
	rows[0].OrderDate = to
	newer := save(at.Add(time.Hour))
	if len(newer.Changes) != 1 || newer.Changes[0].Kind != "revised" || newer.Rows[0].Input.Article != "new" {
		t.Fatalf("metadata revision missing: %+v", newer)
	}
	if repeat := save(at.Add(2 * time.Hour)); len(repeat.Changes) != 1 {
		t.Fatalf("unchanged row generated another revision: %+v", repeat)
	}
	rows[0].Article = "old"
	for _, stale := range []time.Time{at, at.Add(2 * time.Hour)} {
		if latest := save(stale); latest.CheckedAt == first.CheckedAt || latest.Rows[0].Input.Article != "new" || len(latest.Changes) != 1 {
			t.Fatalf("stale snapshot replaced latest: %+v", latest)
		}
	}
	if other, err := d.WBStatement("a", "2026-12-14", "2026-12-20"); err != nil || other.Confirmed {
		t.Fatalf("date window leaked: %+v %v", other, err)
	}
	state, err := fileRepository(path).Read()
	if err != nil || len(state.Records) != 0 || len(state.Corrections) != 0 || len(state.WBStatements) != 1 {
		t.Fatalf("financial import modified the stock ledger: %+v %v", state, err)
	}
}
