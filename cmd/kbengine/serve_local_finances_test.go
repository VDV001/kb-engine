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
	const expense = `{"kind":"expense","amount":"350","category":"Еда"}`
	if got := do(h, http.MethodPost, endpoint, expense, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated write: %d", got.Code)
	}
	if got := do(h, http.MethodPost, endpoint, expense, token); got.Code != http.StatusCreated {
		t.Fatalf("first expense: %d %s", got.Code, got.Body)
	}
	rows := transactions(t, open(), token)
	if len(rows) != 1 || rows[0]["amount"] != "350.00" {
		t.Fatalf("journal after reopening: %#v", rows)
	}
	if info, err := os.Stat(filepath.Join(dir, "users", "personal", "fin", "journal.jsonl")); err != nil || info.Size() == 0 {
		t.Fatalf("journal was not written to the selected folder: %v", err)
	}
}
