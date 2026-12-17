package marketledger

import (
	"errors"

	"github.com/daniil/kb-engine/internal/domain"
)

var (
	// ErrLimit indicates that the local ledger has reached its record or correction limit.
	ErrLimit = errors.New("достигнут предел демонстрационного журнала: 500 операций")
	// ErrDemoMix indicates that the requested source operation requires a demo ledger.
	ErrDemoMix = errors.New("этот журнал уже содержит ручные операции. Для демоданных откройте отдельный профиль")
)

// Record stores a movement and any provenance supplied by its marketplace feed.
type Record struct {
	Version     int                        `json:"version,omitempty"`
	AccruedOn   string                     `json:"accruedOn,omitempty"`
	PaidOn      string                     `json:"paidOn,omitempty"`
	ExternalKey string                     `json:"externalKey,omitempty"`
	Input       domain.MarketMovementInput `json:"input"`
	Source      *ExternalSKU               `json:"source,omitempty"`

	// AdvertisingAccrualKey links the report's Advertising component to the
	// financial accrual's ExternalKey for the same marketplace, cabinet and SKU.
	AdvertisingAccrualKey string `json:"advertisingAccrualKey,omitempty"`
	// SuppressedAdvertising preserves the reported amount when the accrual
	// takes precedence. It is ledger state and must be zero on incoming rows.
	SuppressedAdvertising int64 `json:"suppressedAdvertising,omitzero"`
}

// Repository reads ledger snapshots and persists updates whose callback returns true without an error.
type Repository interface {
	Read() (State, error)
	Update(func(*State) (bool, error)) error
}

// Ledger manages movements, catalog bindings, and marketplace imports.
type Ledger struct {
	repository Repository
}

// New constructs a ledger backed by repo.
func New(repo Repository) *Ledger { return &Ledger{repository: repo} }

// SaleOrigin identifies the source record and settlement dates behind an imported sale.
type SaleOrigin struct {
	ExternalKey string      `json:"externalKey"`
	SKU         ExternalSKU `json:"sku"`
	Version     int         `json:"version"`
	AccruedOn   string      `json:"accruedOn"`
	PaidOn      string      `json:"paidOn"`
}

// View combines a calculated ledger with the metadata needed to display or edit it.
type View struct {
	Editable    map[int64]bool
	Corrections []Correction
	SaleOrigins map[int64]SaleOrigin
	Sources     Sources
	Ledger      domain.MarketLedger
	Catalog     Catalog
	Demo        bool
}

// Report calculates the ledger for the requested period and returns its catalog and provenance.
func (l *Ledger) Report(from, to string) (View, error) {
	state, err := l.repository.Read()
	if err != nil {
		return View{}, err
	}
	state.prepare()
	view, err := calculate(&state, from, to)
	isDemo := false
	editable := map[int64]bool{}
	for i, row := range state.Records {
		isDemo = isDemo || row.ExternalKey != ""
		if manualMovement(row) {
			editable[int64(i)+1] = true
		}
	}
	origins := map[int64]SaleOrigin{}
	recordOrigin := func(id int64) {
		row := state.Records[id-1]
		if row.Source != nil {
			origins[id] = SaleOrigin{ExternalKey: row.ExternalKey, SKU: *row.Source, Version: row.Version, AccruedOn: row.AccruedOn, PaidOn: row.PaidOn}
		}
	}
	for _, sale := range view.Sales {
		recordOrigin(sale.ID)
	}
	for _, ret := range view.Returns {
		recordOrigin(ret.OriginalSaleID)
	}

	return View{Ledger: view, Catalog: state.Catalog, Demo: isDemo, Sources: state.Sources, SaleOrigins: origins, Editable: editable, Corrections: state.Corrections}, err
}

// Add appends a movement after validating the resulting ledger.
func (l *Ledger) Add(in domain.MarketMovementInput) error {
	return l.append([]Record{{Input: in}}, nil, false)
}

// ImportWithBindings adds demo records and their initial SKU bindings.
// Reimporting an existing external key leaves the stored record intact.
func (l *Ledger) ImportWithBindings(rows []Record, bindings []Binding) error {
	return l.append(rows, bindings, true)
}

func (l *Ledger) append(in []Record, initial []Binding, demo bool) error {
	return l.repository.Update(func(state *State) (bool, error) {
		existing := map[string]bool{}
		hasDemo := false
		for _, row := range state.Records {
			existing[row.ExternalKey] = true
			hasDemo = hasDemo || row.ExternalKey != ""
		}
		if demo && len(state.Records) > 0 && !hasDemo {
			return false, ErrDemoMix
		}
		changed := state.appendMissingRecords(in, existing)
		changed = state.Catalog.addInitialBindings(initial) || changed
		if !changed {
			return false, nil
		}
		// ponytail: process at most 500 operations per local ledger. For larger
		// datasets maintain projections and replay only affected products.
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

func (s *State) appendMissingRecords(rows []Record, existing map[string]bool) bool {
	changed := false
	for _, row := range rows {
		if row.ExternalKey != "" && existing[row.ExternalKey] {
			continue
		}
		s.Records = append(s.Records, row)
		existing[row.ExternalKey] = true
		changed = true
	}
	return changed
}

func calculate(state *State, from, to string) (domain.MarketLedger, error) {
	movements := make([]domain.MarketMovement, 0, len(state.Records))
	products := map[ExternalSKU]string{}
	for _, b := range state.Catalog.Bindings {
		products[b.ExternalSKU] = b.Product
	}
	for i, row := range state.Records {
		input := row.Input
		if row.Source != nil {
			product, found := products[*row.Source]
			if !found {
				continue
			}
			input.Product = product
		}
		newMovement := domain.NewMarketMovement
		if row.ExternalKey != "" {
			newMovement = domain.NewImportedMarketMovement
		}
		m, err := newMovement(int64(i)+1, input)
		if err != nil {
			return domain.MarketLedger{}, err
		}
		movements = append(movements, *m)
	}
	return domain.CalculateMarketLedger(movements, from, to)
}
