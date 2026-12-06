package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalFinancesWritesAndReopensJournal(t *testing.T) {
	dir := t.TempDir()
	const token = "local-test-token"
	open := func() http.Handler {
		t.Helper()
		h, err := localFinanceHandler(t.Context(), dir, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return newServeServer("127.0.0.1:0", h, token, nil).Handler
	}
	h := open()
	const endpoint = "/api/finances/transactions"
	const expense = `{"kind":"expense","amount":"350,75","currency":"RUB","category":"Еда","subcategory":"Супермаркет"}`
	if got := do(h, http.MethodPost, endpoint, expense, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated write: %d", got.Code)
	}
	if got := do(h, http.MethodPost, endpoint, expense, token); got.Code != http.StatusCreated {
		t.Fatalf("first expense: %d %s", got.Code, got.Body)
	}
	const income = `{"kind":"income","amount":"19.99","currency":"EUR","source":"Работа → Премия"}`
	if got := do(h, http.MethodPost, endpoint, income, token); got.Code != http.StatusCreated {
		t.Fatalf("first income: %d %s", got.Code, got.Body)
	}
	const invalid = `{"kind":"expense","amount":"12abc","category":"Еда"}`
	if got := do(h, http.MethodPost, endpoint, invalid, token); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid amount: %d %s", got.Code, got.Body)
	}
	reopened := open()
	for _, read := range []string{"/api/finances", "/api/finances/summary"} {
		if got := do(reopened, http.MethodGet, read, "", token); got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: status %d cache %q", read, got.Code, got.Header().Get("Cache-Control"))
		}
	}
	rows := transactions(t, reopened, token)
	if len(rows) != 2 {
		t.Fatalf("journal after reopening: %#v", rows)
	}
	for _, row := range rows {
		switch row["kind"] {
		case "expense":
			if row["amount"] != "350.75" || row["category"] != "Еда" || row["subcategory"] != "Супермаркет" {
				t.Fatalf("expense after reopening: %#v", row)
			}
		case "income":
			if row["amount"] != "19.99" || row["currency"] != "EUR" || row["source"] != "Работа → Премия" {
				t.Fatalf("income after reopening: %#v", row)
			}
		default:
			t.Fatalf("unrecognized journal entry: %#v", row)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "users", "personal", "fin", "journal.jsonl")); err != nil || info.Size() == 0 {
		t.Fatalf("journal was not written to the selected folder: %v", err)
	}
}
