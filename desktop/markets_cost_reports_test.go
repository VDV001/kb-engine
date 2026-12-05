package main

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

type importedCostReport struct {
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	Applied   int    `json:"applied"`
	Rejected  int    `json:"rejected"`
	Rows      []struct {
		Line    int    `json:"line"`
		Article string `json:"article"`
		Raw     string `json:"raw"`
		Status  string `json:"status"`
		Value   string `json:"value"`
		Reason  string `json:"reason"`
	} `json:"rows"`
}

func reloadCostSettings(t *testing.T, settings *folderSettings) *folderSettings {
	t.Helper()
	cfg, err := desktopconfig.Read(settings.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened := &folderSettings{path: settings.path, home: settings.home, cfg: cfg}
	reopened.publish()
	return reopened
}

// Decode the response as the renderer receives it, so the test checks the
// names and types of the fields used by the report view.
func reportFromWindow(t *testing.T, a *App, cabinet, id string) *importedCostReport {
	t.Helper()
	value, err := a.MarketsCostImportReport(cabinet, id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var report *importedCostReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestCostImportReportAfterRestartWithoutSource(t *testing.T) {
	s, _, _ := newServerSettings(t)
	cabinet, err := s.AddOzon("Тестовый магазин", "42", "k-1", false)
	if err != nil {
		t.Fatal(err)
	}
	legacy := fmt.Sprintf(`{%q:{"RETAINED":73000}}`, cabinet.ID)
	if err := os.WriteFile(s.costsPath(), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "costs.csv")
	if err := os.WriteFile(input, []byte("Артикул;Себестоимость\nDUP;0\n\nRETAINED;дорого\nDUP;155,25\nNEW;нет\nFREE;0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := (&App{settings: s}).MarketsImportCosts(cabinet.ID, input)
	if err != nil || imported.Read != 2 || len(imported.Problems) != 3 || imported.Costs["DUP"] != 155.25 || imported.Report == nil {
		t.Fatalf("import = %+v, %v", imported, err)
	}
	if err := os.Rename(input, input+".old"); err != nil {
		t.Fatal(err)
	}

	reopened := reloadCostSettings(t, s)
	a := &App{settings: reopened}
	report := reportFromWindow(t, a, cabinet.ID, "")
	if report == nil || report.ID == "" || report.ID != imported.Report.ID || report.Applied != 2 || report.Rejected != 2 || len(report.Rows) != 5 {
		t.Fatalf("persisted report = %+v", report)
	}
	if _, err := time.Parse(time.RFC3339, report.CreatedAt); err != nil {
		t.Fatalf("createdAt = %q: %v", report.CreatedAt, err)
	}
	for i, want := range []struct {
		line                   int
		article, status, value string
	}{
		{2, "DUP", "superseded", "0.00"},
		{4, "RETAINED", "rejected", "730.00"},
		{5, "DUP", "applied", "155.25"},
		{6, "NEW", "rejected", ""},
		{7, "FREE", "applied", "0.00"},
	} {
		got := report.Rows[i]
		if got.Line != want.line || got.Article != want.article || got.Status != want.status || got.Value != want.value {
			t.Errorf("report row %d = %+v, want %+v", i, got, want)
		}
	}
	if report.Rows[0].Reason != "заменена строкой 5" {
		t.Errorf("superseded row does not refer to the winning source line: %+v", report.Rows[0])
	}
	if report.Rows[1].Raw != "дорого" || report.Rows[1].Reason == "" {
		t.Errorf("rejected input and reason are not saved: %+v", report.Rows[1])
	}

	if _, err := reopened.SetCost(cabinet.ID, "DUP", "777"); err != nil {
		t.Fatal(err)
	}
	got := reportFromWindow(t, a, cabinet.ID, report.ID)
	if !reflect.DeepEqual(got, report) {
		t.Fatalf("report by ID changed: %+v, want %+v", got, report)
	}
	costs, err := reopened.costsOf(cabinet.ID)
	if err != nil || costs["DUP"].Kopecks() != 77700 || costs["RETAINED"].Kopecks() != 73000 {
		t.Fatalf("saved costs after reopening report: %v, %v", costs, err)
	}
}

func TestCostImportReportLookupByIDWithinCabinet(t *testing.T) {
	s, _, _ := newServerSettings(t)
	first, err := s.AddOzon("Тестовый магазин", "42", "k-1", false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddOzon("Другой магазин", "43", "k-2", false)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{settings: s}
	if report := reportFromWindow(t, a, first.ID, ""); report != nil {
		t.Fatalf("unexpected report before import: %+v", report)
	}
	input := filepath.Join(t.TempDir(), "costs.csv")
	var imports []costImport
	for _, content := range []string{"Артикул;Себестоимость\nTEST;12,49\n", "Артикул;Себестоимость\nTEST;13\n"} {
		if err := os.WriteFile(input, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		result, err := a.MarketsImportCosts(first.ID, input)
		if err != nil || result.Report == nil {
			t.Fatalf("import = %+v, %v", result, err)
		}
		imports = append(imports, result)
	}
	if imports[0].Report.ID == imports[1].Report.ID {
		t.Fatal("two imports share an ID")
	}
	if report := reportFromWindow(t, a, first.ID, ""); report == nil || report.ID != imports[1].Report.ID {
		t.Fatalf("latest report = %+v", report)
	}
	if report := reportFromWindow(t, a, first.ID, imports[0].Report.ID); report == nil || report.Rows[0].Value != "12.49" {
		t.Fatalf("earlier report = %+v", report)
	}
	if report := reportFromWindow(t, a, other.ID, imports[0].Report.ID); report != nil {
		t.Fatalf("another cabinet can open the report: %+v", report)
	}
	if report := reportFromWindow(t, a, first.ID, "unknown"); report != nil {
		t.Fatalf("unexpected report for unknown ID: %+v", report)
	}
	if report, err := a.MarketsCostImportReport("missing-cabinet", ""); err == nil || report != nil {
		t.Errorf("unknown cabinet returned %+v, %v", report, err)
	}
	raw, err := os.ReadFile(s.costsPath())
	if err != nil || bytes.Contains(raw, []byte(input)) || bytes.Contains(raw, []byte("costs.csv")) {
		t.Fatalf("source path was persisted or costs cannot be read: %v", err)
	}
}

func TestCostImportSaveFailureLeavesStateAndReturnsNoSuccess(t *testing.T) {
	s, _, _ := newServerSettings(t)
	cabinet, err := s.AddOzon("Тестовый магазин", "42", "k-1", false)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "costs.csv")
	if err := os.WriteFile(input, []byte("Артикул;Себестоимость\nOLD;500\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := s.ImportCosts(cabinet.ID, input)
	if err != nil || original.Report == nil {
		t.Fatalf("first import = %+v, %v", original, err)
	}
	before, err := os.ReadFile(s.costsPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, []byte("Артикул;Себестоимость\nOLD;100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(s.costsPath())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skipf("cannot make state directory read-only: %v", err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if probe, err := os.CreateTemp(dir, "probe"); err == nil {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
		t.Skip("process can write into a read-only directory")
	}

	imported, err := s.ImportCosts(cabinet.ID, input)
	if err == nil || imported.Report != nil || imported.Read != 0 || len(imported.Costs) != 0 {
		t.Errorf("failed save returned a success result: %+v, %v", imported, err)
	}
	after, err := os.ReadFile(s.costsPath())
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("cost state changed on failed save: %s, %v", after, err)
	}
	if report := reportFromWindow(t, &App{settings: s}, cabinet.ID, ""); report == nil || report.ID != original.Report.ID {
		t.Fatalf("latest after failed save: %+v", report)
	}
}
