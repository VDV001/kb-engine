package marketledger

import (
	"errors"
	"fmt"
	"slices"
)

// ErrSourceBatch indicates invalid source rows, metadata, or pagination.
var ErrSourceBatch = errors.New("некорректная партия данных источника")

// SourceStatus records reconciliation totals and progress for one account and report window.
type SourceStatus struct {
	NextCursor        string `json:"nextCursor,omitempty"`
	LastConfirmedAsOf string `json:"lastConfirmedAsOf,omitempty"`
	Platform          string `json:"platform"`
	Account           string `json:"account"`
	From              string `json:"from"`
	To                string `json:"to"`
	AsOf              string `json:"asOf"`
	Expected          int    `json:"expected"`
	Received          int    `json:"received"`
	ExpectedExpenses  int64  `json:"expectedExpenses"`
	Expenses          int64  `json:"expenses"`
	Difference        int64  `json:"difference"`
	Complete          bool   `json:"complete"`
}

// SourceBatch pairs source rows with the expected reconciliation totals.
type SourceBatch struct {
	Incomplete bool
	SourceStatus
	Rows []Record
}

// SourceChange records a new revision of a previously imported operation.
type SourceChange struct {
	OriginalSaleID   int64  `json:"originalSaleId,omitzero"`
	Key              string `json:"key"`
	Platform         string `json:"platform"`
	Account          string `json:"account"`
	Date             string `json:"date"`
	AsOf             string `json:"asOf"`
	PreviousRevision int    `json:"previousRevision"`
	Revision         int    `json:"revision"`
	PreviousExpenses int64  `json:"previousExpenses"`
	Expenses         int64  `json:"expenses"`
}

// Sources contains the latest status of each account and report window and the history of imported revisions.
type Sources struct {
	Status  []SourceStatus `json:"status"`
	Changes []SourceChange `json:"changes"`
}

// Sources returns the stored reconciliation statuses and revision history.
func (l *Ledger) Sources() (Sources, error) {
	state, err := l.repository.Read()
	return state.Sources, err
}

// ApplySources reconciles batches and applies complete reports in one ledger update.
func (l *Ledger) ApplySources(batches []SourceBatch) error {
	return l.repository.Update(func(state *State) (bool, error) {
		if !slices.ContainsFunc(state.Records, func(row Record) bool { return row.ExternalKey != "" }) {
			return false, ErrDemoMix
		}
		changed := false
		for _, batch := range batches {
			applied, err := state.applySource(batch)
			if err != nil {
				return false, err
			}
			changed = changed || applied
		}
		if !changed {
			return false, nil
		}
		if len(state.Records) > 500 {
			return false, ErrLimit
		}
		state.prepare()
		if _, err := calculate(state, "", ""); err != nil {
			return false, err
		}
		return true, nil
	})
}

func recordExpenses(row Record) int64 {
	return row.Input.Commission + row.Input.Logistics + row.Input.Advertising + row.SuppressedAdvertising
}

func sameSourceWindow(a, b SourceStatus) bool {
	return a.Platform == b.Platform && a.Account == b.Account && a.From == b.From && a.To == b.To
}

func (s *State) applySource(batch SourceBatch) (bool, error) {
	status, err := reconcileSourceBatch(batch)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(s.Sources.Status, func(prev SourceStatus) bool {
		return sameSourceWindow(prev, status)
	})
	previousConfirmation := ""
	if i >= 0 {
		previousConfirmation = s.Sources.Status[i].LastConfirmedAsOf
	}
	if status.Complete {
		status.LastConfirmedAsOf = status.AsOf
	} else {
		status.LastConfirmedAsOf = previousConfirmation
	}
	changed := i < 0 || s.Sources.Status[i] != status
	if i < 0 {
		s.Sources.Status = append(s.Sources.Status, status)
	} else {
		s.Sources.Status[i] = status
	}
	if !status.Complete {
		return changed, nil
	}
	rowsChanged, err := s.applySourceRows(status, previousConfirmation != "", batch.Rows)
	if err != nil {
		return false, err
	}
	return changed || rowsChanged, nil
}

func reconcileSourceBatch(batch SourceBatch) (SourceStatus, error) {
	status := batch.SourceStatus
	status.Received = len(batch.Rows)
	status.Expenses = 0
	seen := map[string]bool{}
	for _, row := range batch.Rows {
		if seen[row.ExternalKey] || !validSourceRow(status, row) {
			return SourceStatus{}, ErrSourceBatch
		}
		seen[row.ExternalKey] = true
		status.Expenses += recordExpenses(row)
	}
	status.Difference = status.Expenses - status.ExpectedExpenses
	status.Complete = !batch.Incomplete && status.Received == status.Expected && status.Difference == 0
	return status, nil
}

func validSourceRow(status SourceStatus, row Record) bool {
	return row.ExternalKey != "" && row.Version >= 1 && row.Source != nil &&
		row.Source.Platform == status.Platform && row.Source.Account == status.Account && validSourceAdvertising(row)
}

func validSourceAdvertising(row Record) bool {
	if row.SuppressedAdvertising != 0 {
		return false
	}
	// Validate the raw amount before it can be removed from ledger replay.
	return row.AdvertisingAccrualKey == "" || (row.AdvertisingAccrualKey != row.ExternalKey &&
		row.Input.Kind == "sale" && row.Input.Advertising >= 0 && row.Input.Advertising <= 1_000_000_000)
}

func (s *State) applySourceRows(status SourceStatus, previouslyConfirmed bool, rows []Record) (bool, error) {
	changed := false
	for _, row := range rows {
		index := slices.IndexFunc(s.Records, func(prev Record) bool { return prev.ExternalKey == row.ExternalKey })
		if index < 0 {
			s.Records = append(s.Records, row)
			if previouslyConfirmed && row.Input.Kind == "return" {
				s.Sources.Changes = append(s.Sources.Changes, SourceChange{Key: row.ExternalKey, Platform: status.Platform, Account: status.Account,
					Date: row.Input.Date, AsOf: status.AsOf, Revision: row.Version, OriginalSaleID: row.Input.OriginalSaleID})
			}
			changed = true
			continue
		}
		prev := s.Records[index]
		if prev.Source != nil && *prev.Source != *row.Source {
			return false, fmt.Errorf("%w: изменился внешний SKU для %s", ErrSourceBatch, row.ExternalKey)
		}
		baseline := max(prev.Version, 1)
		if row.Version <= baseline {
			if row.Version == baseline && canAddAdvertisingLink(prev, row) {
				s.Records[index].AdvertisingAccrualKey = row.AdvertisingAccrualKey
				changed = true
			}
			continue
		}
		s.Sources.Changes = append(s.Sources.Changes, SourceChange{Key: row.ExternalKey, Platform: status.Platform, Account: status.Account, Date: row.Input.Date, AsOf: status.AsOf,
			PreviousRevision: baseline, Revision: row.Version, PreviousExpenses: recordExpenses(prev), Expenses: recordExpenses(row)})
		s.Records[index] = row
		changed = true
	}
	advertisingChanged := s.reconcileAdvertising()
	return changed || advertisingChanged, nil
}

// A batch can supply provenance for an identical sale already seeded by
// ImportWithBindings. A changed link requires a new revision.
func canAddAdvertisingLink(prev, row Record) bool {
	return prev.Source != nil && prev.AdvertisingAccrualKey == "" &&
		row.AdvertisingAccrualKey != "" && prev.Input == row.Input
}

// reconcileAdvertising gives a booked accrual precedence over the same charge
// in an advertising report. It leaves the sale and its other expenses intact.
// ponytail: the link covers one Advertising component on a sale. For an
// aggregated report that spans multiple accruals, model separate expense lines.
func (s *State) reconcileAdvertising() bool {
	accruals := map[string]ExternalSKU{}
	for _, row := range s.Records {
		if row.ExternalKey != "" && row.Source != nil && row.Input.Kind == "sale" && row.AdvertisingAccrualKey == "" {
			accruals[row.ExternalKey] = *row.Source
		}
	}
	changed := false
	for i := range s.Records {
		row := &s.Records[i]
		if row.AdvertisingAccrualKey == "" || row.Source == nil {
			continue
		}
		reported := row.Input.Advertising + row.SuppressedAdvertising
		suppressed := int64(0)
		if sku, found := accruals[row.AdvertisingAccrualKey]; found && sku == *row.Source {
			suppressed = reported
		}
		if row.SuppressedAdvertising != suppressed {
			row.Input.Advertising = reported - suppressed
			row.SuppressedAdvertising = suppressed
			changed = true
		}
	}
	return changed
}
