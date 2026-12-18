package marketledger

import (
	"time"

	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

// WBStatement returns the last reconciled snapshot for the given window.
func (d *Desk) WBStatement(account, from, to string) (usecase.WBStatement, error) {
	return d.ledger.WBStatement(account, from, to)
}

// ReplaceWBStatement verifies and saves a refreshed snapshot.
func (d *Desk) ReplaceWBStatement(account, from, to string, at time.Time, rows []usecase.WBFinanceInput, controls []usecase.WBFinanceControl) (usecase.WBStatement, error) {
	return d.ledger.ReplaceWBStatement(account, from, to, at, rows, controls)
}
