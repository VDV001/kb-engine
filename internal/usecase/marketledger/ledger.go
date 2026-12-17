package marketledger

import (
	"errors"

	"github.com/daniil/kb-engine/internal/domain"
)

var (
	ErrLimit   = errors.New("достигнут предел демонстрационного журнала: 500 операций")
	ErrDemoMix = errors.New("этот журнал уже содержит ручные операции. Для демоданных откройте отдельный профиль")
)

type Record struct {
	ExternalKey string                     `json:"externalKey,omitempty"`
	Input       domain.MarketMovementInput `json:"input"`
}

type Repository interface {
	Read() ([]Record, error)
	Update(func([]Record) ([]Record, bool, error)) error
}

type Ledger struct {
	repository Repository
}

func New(repo Repository) *Ledger { return &Ledger{repository: repo} }

func (l *Ledger) Report(from, to string) (domain.MarketLedger, bool, error) {
	rows, err := l.repository.Read()
	if err != nil {
		return domain.MarketLedger{}, false, err
	}
	view, err := calculate(rows, from, to)
	isDemo := false
	for _, row := range rows {
		isDemo = isDemo || row.ExternalKey != ""
	}
	return view, isDemo, err
}

func (l *Ledger) Add(in domain.MarketMovementInput) error {
	return l.append([]Record{{Input: in}}, false)
}

// In production, already known external operations can be corrected. The fake
// feed is immutable and confirms idempotent re-import of identical fixtures.
func (l *Ledger) Import(rows []Record) error { return l.append(rows, true) }

func (l *Ledger) append(in []Record, demo bool) error {
	return l.repository.Update(func(rows []Record) ([]Record, bool, error) {
		existing := map[string]bool{}
		hasDemo := false
		for _, row := range rows {
			existing[row.ExternalKey] = true
			hasDemo = hasDemo || row.ExternalKey != ""
		}
		if demo && len(rows) > 0 && !hasDemo {
			return nil, false, ErrDemoMix
		}
		changed := false
		for _, row := range in {
			if row.ExternalKey != "" && existing[row.ExternalKey] {
				continue
			}
			rows = append(rows, row)
			existing[row.ExternalKey] = true
			changed = true
		}
		if !changed {
			return nil, false, nil
		}
		// ponytail: replay at most 500 operations per local ledger. For larger
		// datasets persist allocations and replay only affected products.
		if len(rows) > 500 {
			return nil, false, ErrLimit
		}
		if _, err := calculate(rows, "", ""); err != nil {
			return nil, false, err
		}
		return rows, true, nil
	})
}

func calculate(rows []Record, from, to string) (domain.MarketLedger, error) {
	movements := make([]domain.MarketMovement, 0, len(rows))
	for i, row := range rows {
		m, err := domain.NewMarketMovement(int64(i)+1, row.Input)
		if err != nil {
			return domain.MarketLedger{}, err
		}
		movements = append(movements, *m)
	}
	return domain.CalculateMarketLedger(movements, from, to)
}
