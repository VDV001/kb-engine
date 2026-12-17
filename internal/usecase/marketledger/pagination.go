package marketledger

import (
	"context"
	"errors"
	"slices"
)

var (
	ErrFeedUnavailable = errors.New("страница отчета источника недоступна")
	ErrSyncInProgress  = errors.New("этот кабинет уже обновляется. Повторите после завершения загрузки")
)

type SourcePage struct {
	Rows []Record `json:"rows"`
	Next string   `json:"next"`
}

type SourceFeed interface {
	Page(context.Context, SourceStatus, string) (SourcePage, error)
}

type SourceCheckpoint struct {
	Status SourceStatus `json:"status"`
	Rows   []Record     `json:"rows"`
	Next   string       `json:"next"`
}

func sameRun(a, b SourceStatus) bool {
	return a.Platform == b.Platform && a.Account == b.Account && a.AsOf == b.AsOf && a.From == b.From && a.To == b.To
}

func (l *Ledger) Sync(ctx context.Context, feed SourceFeed, status SourceStatus) error {
	if status.Expected < 0 || status.Expected > 500 || status.ExpectedExpenses < 0 {
		return ErrSourceBatch
	}
	var current SourceCheckpoint
	if err := l.repository.Update(func(state *State) (bool, error) {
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
	}); err != nil {
		return err
	}
	// The demo journal is capped at 500 operations. On real feeds the limit
	// must be replaced with provider-aware page budgeting and persisted jobs.
	for range 501 {
		page, err := feed.Page(ctx, status, current.Next)
		if errors.Is(err, ErrFeedUnavailable) {
			return l.recordPage(current, SourcePage{Next: current.Next}, false)
		}
		if err != nil {
			return err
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

func (l *Ledger) recordPage(current SourceCheckpoint, page SourcePage, complete bool) error {
	return l.repository.Update(func(state *State) (bool, error) {
		i := slices.IndexFunc(state.Checkpoints, func(saved SourceCheckpoint) bool { return sameRun(saved.Status, current.Status) })
		if i < 0 || state.Checkpoints[i].Next != current.Next {
			return false, ErrSyncInProgress
		}
		checkpoint := &state.Checkpoints[i]
		for _, row := range page.Rows {
			index := slices.IndexFunc(checkpoint.Rows, func(saved Record) bool { return saved.ExternalKey == row.ExternalKey })
			if index >= 0 {
				old := checkpoint.Rows[index]
				if row.Version != old.Version || row.Input != old.Input {
					return false, ErrSourceBatch
				}
				continue
			}
			checkpoint.Rows = append(checkpoint.Rows, row)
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

func (l *Ledger) noteGap(state *State, status SourceStatus, rows []Record) (bool, error) {
	_, err := state.applySource(SourceBatch{SourceStatus: status, Rows: rows, Incomplete: true})
	return true, err
}
