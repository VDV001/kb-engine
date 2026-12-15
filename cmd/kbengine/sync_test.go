package main

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/financejsonl"
	"github.com/xuri/excelize/v2"
)

// pairedLedger sets up the state every sync starts from: a workbook and a
// ledger that know each other, with a baseline recorded.
func pairedLedger(t *testing.T) (xlsx, ledger string) {
	t.Helper()
	xlsx = workbook(t)
	ledger = filepath.Join(filepath.Dir(xlsx), "transactions.jsonl")

	var out, errb bytes.Buffer
	if code := run([]string{"fin", "sync", "--init", "--from", xlsx, "--ledger", ledger}, &out, &errb); code != 0 {
		t.Fatalf("fin sync --init exit = %d, stderr = %s", code, errb.String())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(ledger), ".sync-state.json")); err != nil {
		t.Fatalf("--init must record the baseline: %v", err)
	}
	return xlsx, ledger
}

func sync(t *testing.T, xlsx, ledger string, extra ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	args := append([]string{"fin", "sync", "--from", xlsx, "--ledger", ledger}, extra...)
	code = run(args, &out, &errb)
	return code, out.String(), errb.String()
}

// editWorkbook changes an amount by hand, the way the owner would.
func editWorkbook(t *testing.T, path, sheet, cell string, amount float64) {
	t.Helper()
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	if err := f.SetCellValue(sheet, cell, amount); err != nil {
		t.Fatalf("edit %s!%s: %v", sheet, cell, err)
	}
	if err := f.Save(); err != nil {
		t.Fatalf("save workbook: %v", err)
	}
	_ = f.Close()
}

func addToLedger(t *testing.T, ledger string) {
	t.Helper()
	var out, errb bytes.Buffer
	if code := run([]string{
		"fin", "add", "--ledger", ledger, "--amount", "777", "--cat", "Прочее",
		"--note", "из терминала", "--date", "2026-05-01",
	}, &out, &errb); code != 0 {
		t.Fatalf("fin add exit = %d, stderr = %s", code, errb.String())
	}
}

func TestRun_finSync_nothingToDo(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	code, stdout, stderr := sync(t, xlsx, ledger)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "nothing to do") {
		t.Errorf("output = %q, want it to say there is nothing to do", stdout)
	}
}

// A dry run has to be dry on both paths. --init is the one that writes to a
// workbook that has never been touched before, so a dry run that lies here
// costs more than anywhere else: the owner asked what would happen and got it.
func TestRun_finSync_initDryRunWritesNothing(t *testing.T) {
	xlsx := workbook(t)
	ledger := filepath.Join(filepath.Dir(xlsx), "transactions.jsonl")
	before := fileDigest(t, xlsx)

	var out, errb bytes.Buffer
	code := run([]string{"fin", "sync", "--init", "--dry-run", "--from", xlsx, "--ledger", ledger}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "dry run") {
		t.Errorf("output = %q, want it marked as a dry run", out.String())
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Error("a dry run wrote the ledger")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(ledger), ".sync-state.json")); !os.IsNotExist(err) {
		t.Error("a dry run wrote the baseline")
	}
	if after := fileDigest(t, xlsx); after != before {
		t.Error("a dry run changed the workbook")
	}
}

// fileDigest is enough to tell "untouched" from "rewritten".
func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return sha256.Sum256(b)
}

func TestRun_finSync_ledgerWins(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	addToLedger(t, ledger)

	code, stdout, stderr := sync(t, xlsx, ledger)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "ledger → workbook") {
		t.Errorf("output = %q, want the direction reported", stdout)
	}
	// The new row reached the sheet and reads back.
	led := readLedgerFile(t, ledger)
	if len(led) != 4 {
		t.Fatalf("ledger has %d rows, want 4", len(led))
	}
	if !workbookHas(t, xlsx, "из терминала") {
		t.Error("the appended row did not reach the workbook")
	}
	// A second run has nothing left to do — the baseline was updated.
	if code, stdout, _ := sync(t, xlsx, ledger); code != 0 || !strings.Contains(stdout, "nothing to do") {
		t.Errorf("second run: exit %d, output %q — the baseline was not recorded", code, stdout)
	}
}

func TestRun_finSync_workbookWins(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	editWorkbook(t, xlsx, "Расходы", "F3", 999.99)

	code, stdout, stderr := sync(t, xlsx, ledger)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "workbook → ledger") {
		t.Errorf("output = %q, want the direction reported", stdout)
	}
	if !ledgerFileHas(t, ledger, `"amount":"999.99"`) {
		t.Error("the edited amount did not reach the ledger")
	}
	// An edited row advances a revision; that is what the next sync reads.
	if !ledgerFileHas(t, ledger, `"rev":2`) {
		t.Error("the edited row did not advance a revision")
	}
}

// Both sides moved. Nothing is written, a report is left behind, and the exit
// code says so — the engine can propose a resolution but must not pick one.
func TestRun_finSync_conflictStopsAndReports(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	addToLedger(t, ledger)
	editWorkbook(t, xlsx, "Расходы", "F3", 999.99)

	before, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}

	code, _, stderr := sync(t, xlsx, ledger)
	if code == 0 {
		t.Fatal("a conflict must not exit 0")
	}
	if !strings.Contains(stderr, "conflict") {
		t.Errorf("stderr = %q, want it to name the conflict", stderr)
	}

	after, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if string(before) != string(after) {
		t.Error("a conflict must leave the ledger untouched")
	}

	reports, err := filepath.Glob(filepath.Join(filepath.Dir(ledger), ".conflict-*.md"))
	if err != nil || len(reports) != 1 {
		t.Fatalf("got %d conflict reports, want 1 (err %v)", len(reports), err)
	}
	body, err := os.ReadFile(reports[0])
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	// The report has to name the rows, or it is just a longer way of saying no.
	for _, want := range []string{"ledger", "workbook", "modified", "added"} {
		if !strings.Contains(strings.ToLower(string(body)), want) {
			t.Errorf("report does not mention %q:\n%s", want, body)
		}
	}
	// And it has to say what each row is. Choosing a side means weighing two
	// versions of the money, which an opaque identifier cannot help with.
	for _, want := range []string{"2026-05-01", "777.00", "из терминала", "999.99"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("report does not describe the row (%q missing):\n%s", want, body)
		}
	}
}

func TestRun_finSync_resolveWorkbook(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	addToLedger(t, ledger)
	editWorkbook(t, xlsx, "Расходы", "F3", 999.99)

	code, stdout, stderr := sync(t, xlsx, ledger, "--resolve", "xlsx")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "workbook → ledger") {
		t.Errorf("output = %q, want the forced direction reported", stdout)
	}
	if !ledgerFileHas(t, ledger, `"amount":"999.99"`) {
		t.Error("the workbook's edit did not win")
	}
	// The terminal entry the workbook never saw is gone, which is what choosing
	// the workbook means.
	if ledgerFileHas(t, ledger, "из терминала") {
		t.Error("resolving to the workbook must drop what only the ledger had")
	}
}

func TestRun_finSync_resolveLedger(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	addToLedger(t, ledger)
	editWorkbook(t, xlsx, "Расходы", "F3", 999.99)

	code, stdout, stderr := sync(t, xlsx, ledger, "--resolve", "jsonl")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "ledger → workbook") {
		t.Errorf("output = %q, want the forced direction reported", stdout)
	}
	if !workbookHas(t, xlsx, "из терминала") {
		t.Error("the ledger's entry did not reach the workbook")
	}
}

func TestRun_finSync_rejectsAnUnknownResolution(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	if code, _, stderr := sync(t, xlsx, ledger, "--resolve", "whichever"); code != 2 {
		t.Errorf("exit = %d, want 2; stderr = %s", code, stderr)
	}
}

// A dry run answers "what would this do" without doing it, which is the
// question worth asking before the first sync of a four-year ledger.
func TestRun_finSync_dryRunChangesNothing(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	addToLedger(t, ledger)

	before, err := os.ReadFile(xlsx)
	if err != nil {
		t.Fatalf("read workbook: %v", err)
	}
	code, stdout, stderr := sync(t, xlsx, ledger, "--dry-run")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "ledger → workbook") {
		t.Errorf("output = %q, want the direction reported", stdout)
	}
	after, err := os.ReadFile(xlsx)
	if err != nil {
		t.Fatalf("read workbook: %v", err)
	}
	if string(before) != string(after) {
		t.Error("a dry run must not touch the workbook")
	}
}

func readLedgerFile(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

func ledgerFileHas(t *testing.T, path, want string) bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	return strings.Contains(string(raw), want)
}

func workbookHas(t *testing.T, path, want string) bool {
	t.Helper()
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer func() { _ = f.Close() }()
	for _, sheet := range []string{"Расходы", "Доходы"} {
		rows, err := f.GetRows(sheet)
		if err != nil {
			continue
		}
		for _, row := range rows {
			for _, v := range row {
				if strings.Contains(v, want) {
					return true
				}
			}
		}
	}
	return false
}

// A dry run has to predict the real run, including its refusals. The workbook
// is locked by LibreOffice while it is open, and --init refuses to write into a
// locked book — so a dry run that reports "N rows would be paired" against a
// lock is telling you about a run that cannot happen.
func TestRun_finSync_initDryRunRefusesALockedWorkbook(t *testing.T) {
	xlsx := workbook(t)
	ledger := filepath.Join(filepath.Dir(xlsx), "transactions.jsonl")
	lock := filepath.Join(filepath.Dir(xlsx), ".~lock."+filepath.Base(xlsx)+"#")
	if err := os.WriteFile(lock, []byte(",user,host,29.07.2026 20:00,"), 0o600); err != nil {
		t.Fatalf("write lock: %v", err)
	}

	var out, errb bytes.Buffer
	code := run([]string{"fin", "sync", "--init", "--dry-run", "--from", xlsx, "--ledger", ledger}, &out, &errb)
	if code == 0 {
		t.Errorf("exit = 0 on a locked workbook; stdout = %q", out.String())
	}
	if !strings.Contains(strings.ToLower(errb.String()), "lock") {
		t.Errorf("stderr = %q, want it to name the lock", errb.String())
	}
}

func TestSyncDuplicateWorkbookID(t *testing.T) {
	for _, kind := range []string{"known", "new"} {
		for _, args := range [][]string{nil, {"--dry-run"}, {"--resolve", "xlsx"}, {"--resolve", "xlsx", "--dry-run"}, {"--resolve", "jsonl"}} {
			t.Run(kind+"/"+strings.Join(args, "_"), func(t *testing.T) {
				xlsx, ledger := pairedLedger(t)
				original, err := os.ReadFile(xlsx)
				if err != nil {
					t.Fatal(err)
				}
				f, err := excelize.OpenFile(xlsx)
				if err != nil {
					t.Fatal(err)
				}
				const sheet = "Расходы"
				if kind == "new" {
					if err := f.SetCellValue(sheet, "I3", newULID()); err != nil {
						t.Fatal(err)
					}
				}
				if err := f.DuplicateRow(sheet, 3); err != nil {
					t.Fatal(err)
				}
				id, err := f.GetCellValue(sheet, "I3")
				if err != nil || id == "" {
					t.Fatalf("missing ID: %v", err)
				}
				if other, err := f.GetCellValue(sheet, "I4"); err != nil || other != id {
					t.Fatalf("ID mismatch: %v", err)
				}
				if err := f.Save(); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				files := []string{xlsx, ledger, statePath(ledger)}
				before := map[string][32]byte{}
				for _, path := range files {
					before[path] = fileDigest(t, path)
				}
				code, out, msg := sync(t, xlsx, ledger, args...)
				if code == 0 || !strings.Contains(msg, "Расходы") || !strings.Contains(msg, "row 3") || !strings.Contains(msg, "row 4") || strings.Contains(out+msg, "202.45") || strings.Contains(out+msg, "Еда") {
					t.Errorf("exit %d, stderr %q", code, msg)
				}
				for _, path := range files {
					if fileDigest(t, path) != before[path] {
						t.Errorf("changed %s", filepath.Base(path))
					}
				}
				if _, err := financejsonl.Load(ledger, time.Now); err != nil {
					t.Error(err)
				}
				if err := os.WriteFile(xlsx, original, 0600); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if code, _, msg := sync(t, xlsx, ledger); code != 0 || fileDigest(t, ledger) != before[ledger] {
						t.Fatalf("repaired sync: %d %s", code, msg)
					}
				}
			})
		}
	}
}

func TestSyncDuplicateIDAcrossSheets(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	f, err := excelize.OpenFile(xlsx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.GetCellValue("Расходы", "I3")
	if err != nil || id == "" {
		t.Fatalf("expense ID: %v", err)
	}
	if err := f.SetCellValue("Доходы", "E3", id); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	code, _, msg := sync(t, xlsx, ledger, "--resolve", "xlsx")
	if code == 0 || !strings.Contains(msg, "Расходы row 3") || !strings.Contains(msg, "Доходы row 3") {
		t.Fatalf("exit %d, stderr %q", code, msg)
	}
}

func TestSyncDuplicateIDOnClearedRow(t *testing.T) {
	xlsx, ledger := pairedLedger(t)
	f, err := excelize.OpenFile(xlsx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.GetCellValue("Расходы", "I3")
	if err != nil || id == "" {
		t.Fatalf("expense ID: %v", err)
	}
	// A user cleared all visible cells of a copy, leaving only its hidden ID.
	if err := f.SetCellValue("Расходы", "I5", id); err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellValue("Расходы", "F3", 910); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	before := fileDigest(t, xlsx)
	code, _, msg := sync(t, xlsx, ledger, "--resolve", "jsonl")
	if code == 0 || !strings.Contains(msg, "Расходы row 3") || !strings.Contains(msg, "Расходы row 5") || fileDigest(t, xlsx) != before {
		t.Fatalf("exit %d, stderr %q, workbook changed %t", code, msg, fileDigest(t, xlsx) != before)
	}
}
