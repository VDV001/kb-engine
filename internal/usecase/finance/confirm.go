package finance

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// ErrStaleConfirmation means a later confirmation for the account has already been saved.
var ErrStaleConfirmation = errors.New("остаток уже подтверждён позже, обновите страницу перед новой записью")

// BalanceChange is one confirmation of an account's balance: человек посмотрел
// в приложение банка и назвал число.
type BalanceChange struct {
	Bank    string
	Balance domain.Money
	// Create заводит счет, которого еще нет; без него незнакомое имя — отказ:
	// опечатка и новый счет снаружи неотличимы, решает человек.
	Create bool
	// Currency — валюта счета; nil — прежняя (у нового счета — валюта книги).
	// Rate — курс к валюте книги, только вместе с Currency.
	Currency *domain.Currency
	Rate     domain.Rate
	// Seen holds the expenses present in the journal at confirmation, if read.
	Seen []string
}

// ConfirmBalance returns the accounts and confirmations after c: остаток,
// день подтверждения и его момент — из часов now, то есть в поясе человека.
// Счет ищется как везде (SameAccountName), имя остается прежним. Входы не
// меняются: вызывающий пишет результат условной записью и при конфликте зовет
// снова по свежему.
func ConfirmBalance(accounts []domain.Account, confs Confirmations, c BalanceChange, now func() time.Time) ([]domain.Account, Confirmations, error) {
	i, err := accountIndexForConfirmation(accounts, c)
	if err != nil {
		return nil, nil, err
	}

	name, currency, rate := c.Bank, domain.Currency{}, domain.UnknownRate()
	if i >= 0 {
		name, currency, rate = accounts[i].Bank(), accounts[i].Currency(), accounts[i].Rate()
	}
	switch {
	case c.Currency != nil:
		currency, rate = *c.Currency, c.Rate
	case c.Rate.Known():
		return nil, nil, fmt.Errorf("%w: a rate without a currency", domain.ErrInvalidAccount)
	}
	// Остальное проверяет домен: пустое имя, день из будущего, курс у счета в
	// валюте книги.
	at := now()
	if previous, known := confs.At(name); known && previous.After(at) {
		return nil, nil, ErrStaleConfirmation
	}
	acc, err := domain.NewForeignAccount(name, c.Balance, currency, rate, at, now)
	if err != nil {
		return nil, nil, err
	}

	out := slices.Clone(accounts)
	if i >= 0 {
		out[i] = acc
	} else {
		out = append(out, acc)
	}
	next := maps.Clone(confs)
	if next == nil {
		next = Confirmations{}
	}
	maps.DeleteFunc(next, func(k string, _ Confirmation) bool { return domain.SameAccountName(k, acc.Bank()) })
	next[acc.Bank()] = Confirmation{At: at, Seen: slices.Clone(c.Seen)}
	return out, next, nil
}

func accountIndexForConfirmation(accounts []domain.Account, c BalanceChange) (int, error) {
	i := accountIndex(accounts, c.Bank)
	switch {
	case c.Create && i >= 0:
		return -1, fmt.Errorf("%w: %q", domain.ErrAccountExists, accounts[i].Bank())
	case !c.Create && i < 0:
		known := make([]string, 0, len(accounts))
		for _, a := range accounts {
			known = append(known, a.Bank())
		}
		return -1, fmt.Errorf("%w: %q — known: %s", domain.ErrUnknownAccount, c.Bank, strings.Join(known, ", "))
	}
	return i, nil
}
