package marketledger

import (
	"time"

	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// OzonJournal reads a statement from the manual journal, separate from demo data.
func (d *Desk) OzonJournal(account string, day time.Time) (usecase.OzonJournalDay, error) {
	return d.ledger.OzonJournal(account, day)
}

// ReplaceOzonJournal saves one fully verified day in the manual journal.
func (d *Desk) ReplaceOzonJournal(account string, day, checkedAt time.Time, docs []markets.OzonAccrualDocument) (usecase.OzonJournalDay, error) {
	return d.ledger.ReplaceOzonJournal(account, day, checkedAt, docs)
}
