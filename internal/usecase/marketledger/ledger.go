package marketledger

import (
	"errors"
	"sync"

	"github.com/daniil/kb-engine/internal/domain"
)

var ErrLimit = errors.New("достигнут предел демонстрационного журнала: 500 операций")

type Record struct {
	ExternalKey string                     `json:"externalKey,omitempty"`
	Input       domain.MarketMovementInput `json:"input"`
}

type Repository interface {
	Read() ([]Record, error)
	Write([]Record) error
}

type Ledger struct {
	repository Repository
	mu         sync.Mutex
}

func New(repo Repository) *Ledger { return &Ledger{repository: repo} }

func (l *Ledger) Report(from, to string) (domain.MarketLedger, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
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
	return l.append([]Record{{Input: in}})
}

// In production, already known external operations can be corrected. The fake
// feed is immutable and confirms idempotent re-import of identical fixtures.
func (l *Ledger) Import(rows []Record) error { return l.append(rows) }

func (l *Ledger) append(in []Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.repository.Read()
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for _, row := range rows {
		existing[row.ExternalKey] = true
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
		return nil
	}
	// ponytail: the demo replays at most 500 operations per local ledger.
	// For larger datasets persist allocations and replay only affected products.
	if len(rows) > 500 {
		return ErrLimit
	}
	if _, err := calculate(rows, "", ""); err != nil {
		return err
	}
	return l.repository.Write(rows)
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
