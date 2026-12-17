package marketledger

import (
	"errors"
	"strings"

	"github.com/daniil/kb-engine/internal/domain"
)

var (
	// ErrMovementLocked indicates that a movement cannot be edited manually.
	ErrMovementLocked = errors.New("эта операция поступила из отчета площадки. Обновите источник")
	// ErrMovementChanged indicates that the requested revision is stale.
	ErrMovementChanged = errors.New("операция уже изменилась. Откройте ее заново")
	// ErrCorrectionReason indicates a missing or invalid reason for an edit.
	ErrCorrectionReason = errors.New("укажите причину исправления")
)

// MovementEditRequest supplies replacement fields, the expected revision, and a reason.
type MovementEditRequest struct {
	Input    domain.MarketMovementInput `json:"input"`
	Revision int                        `json:"revision"`
	Reason   string                     `json:"reason"`
}

// Correction records the previous and current values of an edited movement.
type Correction struct {
	ID       int64                      `json:"id"`
	Revision int                        `json:"revision"`
	Reason   string                     `json:"reason"`
	Previous domain.MarketMovementInput `json:"previous"`
	Current  domain.MarketMovementInput `json:"current"`
}

// EditableMovement is a manual receipt or sale with its current revision.
type EditableMovement struct {
	ID       int64                      `json:"id"`
	Revision int                        `json:"revision"`
	Input    domain.MarketMovementInput `json:"input"`
}

func manualMovement(row Record) bool {
	return row.ExternalKey == "" && row.Source == nil && (row.Input.Kind == "receipt" || row.Input.Kind == "sale")
}

// Movement returns the editable receipt or sale with the given internal ID.
func (l *Ledger) Movement(id int64) (EditableMovement, error) {
	state, err := l.repository.Read()
	if err != nil {
		return EditableMovement{}, err
	}
	if id < 1 || id > int64(len(state.Records)) {
		return EditableMovement{}, domain.ErrMarketMovement
	}
	row := state.Records[id-1]
	if !manualMovement(row) {
		return EditableMovement{}, ErrMovementLocked
	}
	return EditableMovement{ID: id, Revision: max(1, row.Version), Input: row.Input}, nil
}

// Corrections returns the stored audit history for manual edits.
func (l *Ledger) Corrections() ([]Correction, error) {
	state, err := l.repository.Read()
	return state.Corrections, err
}

// Correct edits a manual movement at the expected revision and records the change after successful replay.
func (l *Ledger) Correct(id int64, in MovementEditRequest) error {
	in.Reason = strings.TrimSpace(in.Reason)
	if !validCatalogText(in.Reason, 240) {
		return ErrCorrectionReason
	}
	return l.repository.Update(func(state *State) (bool, error) {
		if id < 1 || id > int64(len(state.Records)) {
			return false, domain.ErrMarketMovement
		}
		existing := &state.Records[id-1]
		if !manualMovement(*existing) {
			return false, ErrMovementLocked
		}
		if max(1, existing.Version) != in.Revision {
			return false, ErrMovementChanged
		}
		if existing.Input.Kind != in.Input.Kind {
			return false, domain.ErrMarketMovement
		}
		if existing.Input == in.Input {
			return false, nil
		}
		if len(state.Corrections) >= 500 {
			return false, ErrLimit
		}
		previous := existing.Input
		existing.Input = in.Input
		existing.Version = in.Revision + 1
		state.prepare()
		if _, err := calculate(state, "", ""); err != nil {
			return false, err
		}
		state.Corrections = append(state.Corrections, Correction{ID: id, Revision: existing.Version, Reason: in.Reason, Previous: previous, Current: in.Input})
		return true, nil
	})
}
