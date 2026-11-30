package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/daniil/kb-engine/internal/adapter/balancestate"
	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/blob/blobfs"
	"github.com/daniil/kb-engine/internal/adapter/financeaccounts"
	"github.com/daniil/kb-engine/internal/adapter/httpapi"
)

func TestFinBalanceUsesJournalSnapshot(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "adjacent journal"
		if explicit {
			name = "explicit journal"
		}
		t.Run(name, func(t *testing.T) {
			book := workbook(t)
			awayFromMidnight(t, time.Local.String())
			ledger := filepath.Join(filepath.Dir(book), "transactions.jsonl")
			args := []string{"fin", "balance", "--from", book, "--bank", "Сбербанк", "--amount", "1000"}
			if explicit {
				ledger = filepath.Join(t.TempDir(), "other.jsonl")
				args = append(args, "--ledger", ledger)
			}

			now := time.Now()
			day := now.Format(time.DateOnly)
			// The clocks disagree with journal order in both directions.
			first := snapshotExpense(now.Add(time.Hour), day, 40)
			second := snapshotExpense(now.Add(-time.Hour), day, 105)
			if err := os.WriteFile(ledger, []byte(first), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			if code := run(args, &out, &stderr); code != 0 {
				t.Fatalf("fin balance exit = %d: %s", code, &stderr)
			}
			if err := os.WriteFile(ledger, []byte(first+second), 0o600); err != nil {
				t.Fatal(err)
			}

			view := ledgerFinances{workbookPath: book, ledgerPath: ledger}
			balances, err := view.Balances()
			if err != nil {
				t.Fatal(err)
			}
			for _, balance := range balances {
				if balance.Bank == "Сбербанк" {
					if got := balance.Current.String(); got != "895.00" {
						t.Fatalf("current balance = %s, want 895.00", got)
					}
					return
				}
			}
			t.Fatal("Сбербанк missing from balances")
		})
	}
}

func TestFinBalanceReadsLegacyConfirmation(t *testing.T) {
	book := workbook(t)
	awayFromMidnight(t, time.Local.String())
	confirmBalance(t, book, "Сбербанк", "1000")
	now := time.Now()
	at := now.Add(-time.Minute)
	day := now.Format(time.DateOnly)
	// The old format has only the moment. Compare two IDs around it.
	body := fmt.Appendf(nil, `{"confirmed":{"Сбербанк":%q}}`, at.Format(time.RFC3339Nano))
	if err := os.WriteFile(balancestate.PathNextTo(book), body, 0o600); err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(t.TempDir(), "transactions.jsonl")
	rows := snapshotExpense(at.Add(-time.Second), day, 40) + snapshotExpense(at.Add(time.Second), day, 105)
	if err := os.WriteFile(ledger, []byte(rows), 0o600); err != nil {
		t.Fatal(err)
	}
	view := ledgerFinances{workbookPath: book, ledgerPath: ledger}
	balances, err := view.Balances()
	if err != nil {
		t.Fatal(err)
	}
	for _, balance := range balances {
		if balance.Bank == "Сбербанк" && balance.Current.String() == "895.00" {
			return
		}
	}
	t.Fatalf("legacy confirmation should give a balance of 895.00: %+v", balances)
}

func snapshotExpense(at time.Time, day string, amount int) string {
	id := ulid.MustNew(ulid.Timestamp(at), nil)
	return fmt.Sprintf(`{"id":%q,"kind":"expense","date":%q,"amount":%q,"category":"Транспорт","account":"Сбербанк","rev":1,"updated_at":%q}`+"\n",
		id.String(), day, fmt.Sprint(amount), at.Format(time.RFC3339Nano))
}

func TestBalanceSnapshotThroughTheAPI(t *testing.T) {
	ctx := t.Context()
	store, err := blobfs.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The server is still on November 5 while the account holder is on November 6.
	now := func() time.Time { return time.Date(2026, 11, 5, 20, 30, 0, 0, time.UTC) }
	const accountsKey = "users/anna/fin/accounts.json"
	const legacy = `{"accounts":[{"bank":"Сбербанк","balance":"1000","updated":"2026-11-06","confirmed_at":"2026-11-06T01:30:00+05:00"}]}`
	if _, err := store.Put(ctx, accountsKey, []byte(legacy), ""); err != nil {
		t.Fatal(err)
	}
	sf := storeFinances{ctx: ctx, store: store, journalKey: "users/anna/fin/journal.jsonl",
		accountsKey: accountsKey, vocabKey: "users/anna/fin/finance-aliases.json", now: now}
	h := httpapi.NewServer(nil, nil, nil, sf, nil, nil, httpapi.Documents{}, httpapi.EngineInfo{}, nil, httpapi.WithFinanceWriter(sf))
	postExpense := func(amount string) {
		t.Helper()
		body := fmt.Sprintf(`{"kind":"expense","amount":%q,"category":"Транспорт","account":"Сбербанк","tz":"Asia/Yekaterinburg"}`, amount)
		if rec := do(h, http.MethodPost, "/api/finances/transactions", body, ""); rec.Code != http.StatusCreated {
			t.Fatalf("POST expense: %d %s", rec.Code, rec.Body)
		}
	}
	checkBalance := func(want string) {
		t.Helper()
		rec := do(h, http.MethodGet, "/api/finances", "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET finances: %d %s", rec.Code, rec.Body)
		}
		var out struct {
			Accounts []struct{ Bank, Balance, Current string } `json:"accounts"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Accounts) != 1 || out.Accounts[0].Bank != "Сбербанк" ||
			out.Accounts[0].Balance != "1000.00" || out.Accounts[0].Current != want {
			t.Fatalf("accounts = %+v, want confirmed 1000.00 and current %s", out.Accounts, want)
		}
	}

	// All three writes use the same millisecond. The old confirmation counts
	// the tie as unseen. The new confirmation knows the first expense is seen.
	postExpense("40")
	checkBalance("960.00")
	path := "/api/finances/accounts/" + url.PathEscape("Сбербанк") + "/balance"
	if rec := do(h, http.MethodPut, path, `{"amount":"1000","tz":"Asia/Yekaterinburg"}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("PUT balance: %d %s", rec.Code, rec.Body)
	}
	checkBalance("1000.00")
	postExpense("105")
	checkBalance("895.00")
}

type accountWriteConflict struct {
	blob.Store
	newer              []byte
	loseAcknowledgment bool
}

func (s *accountWriteConflict) Put(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if key == "users/anna/fin/accounts.json" && s.newer != nil {
		newer := s.newer
		s.newer = nil
		if _, err := s.Store.Put(ctx, key, newer, etag); err != nil {
			return "", err
		}
	}
	if key == "users/anna/fin/accounts.json" && s.loseAcknowledgment {
		s.loseAcknowledgment = false
		if _, err := s.Store.Put(ctx, key, data, etag); err != nil {
			return "", err
		}
		return "", blob.ErrTransient
	}
	return s.Store.Put(ctx, key, data, etag)
}

func TestBalanceSnapshotRejectsAConcurrentConfirmationOnRetry(t *testing.T) {
	for name, concurrentAt := range map[string]string{
		"later clock": "2026-11-06T02:00:01Z",
		"equal clock": "2026-11-06T02:00:00Z",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			store, err := blobfs.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			const accountsKey = "users/anna/fin/accounts.json"
			const old = `{"accounts":[{"bank":"Сбербанк","balance":"1000","updated":"2026-11-06","confirmed_at":"2026-11-06T00:00:00Z"}]}`
			newer := fmt.Sprintf(`{"accounts":[{"bank":"Сбербанк","balance":"900","updated":"2026-11-06","confirmed_at":%q,"seen_expenses":["already-seen"]}]}`, concurrentAt)
			if _, err := store.Put(ctx, accountsKey, []byte(old), ""); err != nil {
				t.Fatal(err)
			}
			sf := storeFinances{
				ctx: ctx, store: &accountWriteConflict{Store: store, newer: []byte(newer)},
				journalKey: "users/anna/fin/journal.jsonl", accountsKey: accountsKey,
				now: func() time.Time { return time.Date(2026, 11, 6, 2, 0, 0, 0, time.UTC) },
			}
			h := httpapi.NewServer(nil, nil, nil, sf, nil, nil, httpapi.Documents{}, httpapi.EngineInfo{}, nil, httpapi.WithFinanceWriter(sf))
			path := "/api/finances/accounts/" + url.PathEscape("Сбербанк") + "/balance"
			rec := do(h, http.MethodPut, path, `{"amount":"950","tz":"UTC"}`, "")
			if rec.Code != http.StatusConflict {
				t.Errorf("PUT older balance: %d %s, want HTTP 409", rec.Code, rec.Body)
			}
			saved, err := store.Get(ctx, accountsKey)
			if err != nil {
				t.Fatal(err)
			}
			if string(saved.Data) != newer {
				t.Errorf("newer confirmation was overwritten: %s", saved.Data)
			}
		})
	}
}

func TestBalanceSnapshotRetriesWithoutReplacingAnUnrelatedConfirmation(t *testing.T) {
	const key = "users/anna/fin/accounts.json"
	const original = `{"bank":"Сбербанк","balance":"1000","updated":"2026-11-06","confirmed_at":"2026-11-06T02:00:00Z","seen_expenses":[]}`
	const other = `{"bank":"ВТБ","balance":"900","updated":"2026-11-06","confirmed_at":"2026-11-06T02:00:00Z","seen_expenses":["already-seen"]}`
	for _, scenario := range []struct {
		name               string
		concurrent         string
		loseAcknowledgment bool
	}{
		{name: "other account", concurrent: `{"accounts":[` + original + "," + other + `]}`},
		{name: "lost acknowledgment", loseAcknowledgment: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := t.Context()
			store, err := blobfs.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Put(ctx, key, []byte(`{"accounts":[`+original+`]}`), ""); err != nil {
				t.Fatal(err)
			}
			conflict := &accountWriteConflict{Store: store, loseAcknowledgment: scenario.loseAcknowledgment}
			if scenario.concurrent != "" {
				conflict.newer = []byte(scenario.concurrent)
			}
			sf := storeFinances{
				ctx: ctx, store: conflict, journalKey: "users/anna/fin/journal.jsonl", accountsKey: key,
				now: func() time.Time { return time.Date(2026, 11, 6, 2, 0, 0, 0, time.UTC) },
			}
			h := httpapi.NewServer(nil, nil, nil, sf, nil, nil, httpapi.Documents{}, httpapi.EngineInfo{}, nil, httpapi.WithFinanceWriter(sf))
			path := "/api/finances/accounts/" + url.PathEscape("Сбербанк") + "/balance"
			rec := do(h, http.MethodPut, path, `{"amount":"950","tz":"UTC"}`, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT balance: %d %s, want HTTP 200", rec.Code, rec.Body)
			}
			saved, err := store.Get(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			book, err := financeaccounts.Parse(key, saved.Data, sf.readNow)
			if err != nil {
				t.Fatal(err)
			}
			if book.Accounts[0].Balance().String() != "950.00" {
				t.Fatalf("target balance = %s, want 950.00", book.Accounts[0].Balance())
			}
			if scenario.concurrent != "" {
				confirmation, _ := book.Confirmations.For("ВТБ")
				if len(book.Accounts) != 2 || book.Accounts[1].Balance().String() != "900.00" ||
					!slices.Equal(confirmation.Seen, []string{"already-seen"}) {
					t.Fatalf("unrelated confirmation was changed: %s", saved.Data)
				}
			}
		})
	}
}
