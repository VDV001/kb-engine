package marketledger

import (
	"cmp"
	"context"
	"errors"
	"slices"
)

var (
	// ErrFeedUnavailable indicates that a feed page could not be retrieved.
	ErrFeedUnavailable = errors.New("страница отчета источника недоступна")
	// ErrSyncInProgress indicates that the saved cursor changed while a page was being fetched.
	ErrSyncInProgress = errors.New("этот кабинет уже обновляется. Повторите после завершения загрузки")
)

// SourcePage contains feed records and the cursor for the next page, if any.
type SourcePage struct {
	Rows []Record `json:"rows"`
	Next string   `json:"next"`
}

// SourceFeed retrieves one page of a marketplace report at the given cursor.
type SourceFeed interface {
	Page(context.Context, SourceStatus, string) (SourcePage, error)
}

// SourceCheckpoint stores pending feed rows and the cursor used to resume a sync.
type SourceCheckpoint struct {
	Status SourceStatus `json:"status"`
	Rows   []Record     `json:"rows"`
	Next   string       `json:"next"`
}

func sameRun(a, b SourceStatus) bool {
	return sameSourceWindow(a, b) && a.AsOf == b.AsOf
}

// Sync resumes a feed from its saved cursor and applies rows once the report reconciles.
func (l *Ledger) Sync(ctx context.Context, feed SourceFeed, status SourceStatus) error {
	if status.Expected < 0 || status.Expected > 500 || status.ExpectedExpenses < 0 {
		return ErrSourceBatch
	}
	current, err := l.loadCheckpoint(status)
	if err != nil {
		return err
	}
	// ponytail: the demo journal is capped at 500 operations. On real feeds the limit
	// must be replaced with provider-aware page budgeting and persisted jobs.
	for range 501 {
		page, err := feed.Page(ctx, status, current.Next)
		if errors.Is(err, ErrFeedUnavailable) {
			return l.recordPage(current, SourcePage{Next: current.Next}, false)
		}
		if err != nil {
			// Provider errors can contain requests and authentication details.
			return cmp.Or(ctx.Err(), ErrSourceBatch)
		}
		if page.Next != "" && page.Next == current.Next {
			return ErrSourceBatch
		}
		if err := l.recordPage(current, page, page.Next == ""); err != nil {
			return err
		}
		if page.Next == "" {
			return nil
		}
		current.Next = page.Next
	}
	return ErrSourceBatch
}

func (l *Ledger) loadCheckpoint(status SourceStatus) (SourceCheckpoint, error) {
	var current SourceCheckpoint
	err := l.repository.Update(func(state *State) (bool, error) {
		if !slices.ContainsFunc(state.Records, func(row Record) bool { return row.ExternalKey != "" }) {
			return false, ErrDemoMix
		}
		i := slices.IndexFunc(state.Checkpoints, func(saved SourceCheckpoint) bool { return sameRun(saved.Status, status) })
		if i >= 0 {
			current = state.Checkpoints[i]
			return false, nil
		}
		current = SourceCheckpoint{Status: status}
		state.Checkpoints = append(state.Checkpoints, current)
		return true, nil
	})
	return current, err
}

func (l *Ledger) recordPage(current SourceCheckpoint, page SourcePage, complete bool) error {
	return l.repository.Update(func(state *State) (bool, error) {
		i := slices.IndexFunc(state.Checkpoints, func(saved SourceCheckpoint) bool { return sameRun(saved.Status, current.Status) })
		if i < 0 || state.Checkpoints[i].Next != current.Next {
			return false, ErrSyncInProgress
		}
		checkpoint := &state.Checkpoints[i]
		if err := checkpoint.stageRows(page.Rows); err != nil {
			return false, err
		}
		checkpoint.Next = page.Next
		// A staged page does not enter the financial ledger before the full
		// expected quantity and control total have been confirmed.
		status := current.Status
		status.NextCursor = page.Next
		if complete {
			if len(checkpoint.Rows) != status.Expected {
				return l.noteGap(state, status, checkpoint.Rows)
			}
			_, err := state.applySource(SourceBatch{SourceStatus: status, Rows: checkpoint.Rows})
			if err != nil {
				return false, err
			}
			state.Checkpoints = append(state.Checkpoints[:i], state.Checkpoints[i+1:]...)
			state.prepare()
			if _, err := calculate(state, "", ""); err != nil {
				return false, err
			}
			return true, nil
		}
		return l.noteGap(state, status, checkpoint.Rows)
	})
}

func (c *SourceCheckpoint) stageRows(rows []Record) error {
	for _, row := range rows {
		if !validSourceRow(c.Status, row) {
			return ErrSourceBatch
		}
		index := slices.IndexFunc(c.Rows, func(saved Record) bool { return saved.ExternalKey == row.ExternalKey })
		if index < 0 {
			c.Rows = append(c.Rows, row)
			continue
		}
		if err := mergeSourcePageRow(&c.Rows[index], row); err != nil {
			return err
		}
	}
	return nil
}

func mergeSourcePageRow(saved *Record, row Record) error {
	if row.Version != saved.Version || row.Input != saved.Input || saved.Source == nil || *row.Source != *saved.Source ||
		row.AccruedOn != saved.AccruedOn || row.PaidOn != saved.PaidOn {
		return ErrSourceBatch
	}
	if saved.AdvertisingAccrualKey != "" && row.AdvertisingAccrualKey != "" && saved.AdvertisingAccrualKey != row.AdvertisingAccrualKey {
		return ErrSourceBatch
	}
	saved.AdvertisingAccrualKey = cmp.Or(saved.AdvertisingAccrualKey, row.AdvertisingAccrualKey)
	return nil
}

func (l *Ledger) noteGap(state *State, status SourceStatus, rows []Record) (bool, error) {
	_, err := state.applySource(SourceBatch{SourceStatus: status, Rows: rows, Incomplete: true})
	return true, err
}
