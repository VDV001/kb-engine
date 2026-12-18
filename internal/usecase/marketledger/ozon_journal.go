package marketledger

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// ErrOzonJournalMismatch means a statement could not be reconciled against Ozon's totals.
var ErrOzonJournalMismatch = errors.New("данные начислений Ozon не прошли сверку")

// OzonJournalLine preserves a signed amount from the source in kopecks.
type OzonJournalLine struct {
	SKU    string              `json:"sku,omitempty"`
	Kind   markets.AccrualKind `json:"kind"`
	TypeID int                 `json:"typeId,omitzero"`
	Units  int                 `json:"units,omitzero"`
	Amount int64               `json:"amount,string"`
}

// OzonJournalOperation is an accrual document, not a warehouse movement.
type OzonJournalOperation struct {
	ID       string            `json:"id"`
	Unit     string            `json:"unit,omitempty"`
	Total    int64             `json:"total,string"`
	Revision int               `json:"revision"`
	Lines    []OzonJournalLine `json:"lines"`
}

// OzonJournalChange records a difference between two verified statements.
type OzonJournalChange struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	At       string `json:"at"`
	Previous int64  `json:"previous,string"`
	Current  int64  `json:"current,string"`
}

// OzonJournalDay is the last verified statement for one cabinet and accounting date.
type OzonJournalDay struct {
	Account      string                 `json:"account"`
	Day          string                 `json:"day"`
	CheckedAt    string                 `json:"checkedAt"`
	ControlTotal int64                  `json:"controlTotal,string"`
	Total        int64                  `json:"total,string"`
	Confirmed    bool                   `json:"confirmed"`
	Operations   []OzonJournalOperation `json:"operations"`
	Changes      []OzonJournalChange    `json:"changes"`
}

// OzonJournal returns one verified day, or an unconfirmed empty view.
func (l *Ledger) OzonJournal(account string, day time.Time) (OzonJournalDay, error) {
	state, err := l.repository.Read()
	if err != nil {
		return OzonJournalDay{}, err
	}
	date := day.Format(time.DateOnly)
	if i := ozonJournalIndex(state.OzonJournal, account, date); i >= 0 {
		return state.OzonJournal[i], nil
	}
	return OzonJournalDay{Account: account, Day: date}, nil
}

// ReplaceOzonJournal validates a full day before replacing its snapshot.
func (l *Ledger) ReplaceOzonJournal(account string, day, checkedAt time.Time, docs []markets.OzonAccrualDocument) (OzonJournalDay, error) {
	date := day.Format(time.DateOnly)
	result, err := verifiedOzonJournal(account, date, checkedAt.UTC().Format(time.RFC3339Nano), docs)
	if err != nil {
		return OzonJournalDay{}, err
	}
	err = l.repository.Update(func(state *State) (bool, error) {
		// ponytail: statements are stored with the local journal. Move them to
		// indexed storage once the retained history makes whole-file reads slow.
		i := ozonJournalIndex(state.OzonJournal, account, date)
		if i < 0 {
			state.OzonJournal = append(state.OzonJournal, result)
			return true, nil
		}
		previous := state.OzonJournal[i]
		previousCheck, _ := time.Parse(time.RFC3339Nano, previous.CheckedAt)
		if checkedAt.Before(previousCheck) {
			result = previous
			return false, nil
		}
		result.withOzonRevisions(previous)
		state.OzonJournal[i] = result
		return true, nil
	})
	return result, err
}

func ozonJournalIndex(rows []OzonJournalDay, account, date string) int {
	return slices.IndexFunc(rows, func(row OzonJournalDay) bool { return row.Account == account && row.Day == date })
}

func verifiedOzonJournal(account, date, checkedAt string, docs []markets.OzonAccrualDocument) (OzonJournalDay, error) {
	result := OzonJournalDay{Account: account, Day: date, CheckedAt: checkedAt, Confirmed: true, Operations: make([]OzonJournalOperation, 0, len(docs))}
	if !validCatalogText(account, 80) || !marketJournalDate(date) {
		return OzonJournalDay{}, ErrOzonJournalMismatch
	}
	seen := make(map[string]bool, len(docs))
	for _, doc := range docs {
		if !ozonAccrualID(doc.ID) || doc.Day.Format(time.DateOnly) != date || seen[doc.ID] {
			return OzonJournalDay{}, ErrOzonJournalMismatch
		}
		seen[doc.ID] = true
		op, err := verifiedOzonOperation(doc)
		if err != nil {
			return OzonJournalDay{}, err
		}
		if !addOzonKopecks(&result.ControlTotal, doc.Total.Kopecks()) || !addOzonKopecks(&result.Total, op.Total) {
			return OzonJournalDay{}, ErrOzonJournalMismatch
		}
		result.Operations = append(result.Operations, op)
	}
	slices.SortFunc(result.Operations, func(a, b OzonJournalOperation) int { return cmp.Compare(a.ID, b.ID) })
	return result, nil
}

func marketJournalDate(date string) bool {
	parsed, err := time.Parse(time.DateOnly, date)
	return err == nil && parsed.Year() >= 1900
}

func ozonAccrualID(id string) bool {
	if id == "" || len(id) > 80 || id[0] == '0' {
		return false
	}
	for _, digit := range id {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func verifiedOzonOperation(doc markets.OzonAccrualDocument) (OzonJournalOperation, error) {
	op := OzonJournalOperation{ID: doc.ID, Unit: doc.Unit, Revision: 1, Lines: make([]OzonJournalLine, 0, len(doc.Lines))}
	for _, line := range doc.Lines {
		amount := line.Amount.Kopecks()
		if !addOzonKopecks(&op.Total, amount) {
			return OzonJournalOperation{}, ErrOzonJournalMismatch
		}
		op.Lines = append(op.Lines, OzonJournalLine{SKU: line.SKU, Kind: line.Kind, TypeID: line.TypeID, Units: line.Qty, Amount: amount})
	}
	if op.Total != doc.Total.Kopecks() {
		return OzonJournalOperation{}, ErrOzonJournalMismatch
	}
	slices.SortFunc(op.Lines, func(a, b OzonJournalLine) int {
		return cmp.Or(cmp.Compare(a.SKU, b.SKU), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.TypeID, b.TypeID),
			cmp.Compare(a.Units, b.Units), cmp.Compare(a.Amount, b.Amount))
	})
	return op, nil
}

func addOzonKopecks(total *int64, amount int64) bool {
	if (amount > 0 && *total > math.MaxInt64-amount) || (amount < 0 && *total < math.MinInt64-amount) {
		return false
	}
	*total += amount
	return true
}

func (d *OzonJournalDay) withOzonRevisions(previous OzonJournalDay) {
	d.Changes = slices.Clone(previous.Changes)
	old := make(map[string]OzonJournalOperation, len(previous.Operations))
	for _, op := range previous.Operations {
		old[op.ID] = op
	}
	for i := range d.Operations {
		op := &d.Operations[i]
		prev, exists := old[op.ID]
		if !exists {
			d.Changes = append(d.Changes, OzonJournalChange{ID: op.ID, Kind: "added", At: d.CheckedAt, Current: op.Total})
			continue
		}
		delete(old, op.ID)
		op.Revision = prev.Revision
		if op.Unit != prev.Unit || !slices.Equal(op.Lines, prev.Lines) {
			op.Revision++
			d.Changes = append(d.Changes, OzonJournalChange{ID: op.ID, Kind: "revised", At: d.CheckedAt, Previous: prev.Total, Current: op.Total})
		}
	}
	for _, op := range previous.Operations {
		if _, present := old[op.ID]; present {
			d.Changes = append(d.Changes, OzonJournalChange{ID: op.ID, Kind: "removed", At: d.CheckedAt, Previous: op.Total})
		}
	}
}
