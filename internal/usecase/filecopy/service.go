// Package filecopy coordinates a single confirmed copy and its durable outcome.
package filecopy

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// Operation is a copy plan with its current decision and outcome.
type Operation struct {
	ID          string         `json:"id"`
	Source      domain.FileRef `json:"source"`
	Folder      string         `json:"folder"`
	Destination string         `json:"destination"`
	Initiator   string         `json:"initiator"`
	At          time.Time      `json:"at"`
	Expires     time.Time      `json:"expires"`
	Confirmed   bool           `json:"confirmed"`
	State       string         `json:"state"`
	Reason      string         `json:"reason,omitempty"`
}

// Store is the persistence port for plans and outcomes.
type Store interface {
	Create(Operation) error
	Get(id string) (op Operation, claim string, err error)
	Claim(id, action string) (bool, error)
	Finish(Operation) error
}

// Service coordinates confirmation and recording of one copy operation.
type Service struct {
	store Store
	now   func() time.Time
}

// New constructs a service with the given store and clock.
func New(store Store, now func() time.Time) *Service {
	return &Service{store: store, now: now}
}

// Plan records a time-limited proposal without changing the destination.
func (s *Service) Plan(source domain.FileRef, folder, dest, initiator string) (Operation, error) {
	if source.Path == "" || source.Revision == "" || folder == "" || dest == "" {
		return Operation{}, errors.New("incomplete copy plan")
	}
	at := s.now().UTC()
	op := Operation{
		ID: rand.Text(), Source: source, Folder: folder, Destination: dest,
		Initiator: initiator, At: at, Expires: at.Add(10 * time.Minute), State: "pending",
	}
	return op, s.store.Create(op)
}

// Get returns the observed operation state, including expiry and interrupted decisions.
func (s *Service) Get(id string) (Operation, error) {
	op, claim, err := s.store.Get(id)
	if err != nil || op.State != "pending" {
		return op, err
	}
	switch {
	case claim == "confirm":
		op.State, op.Confirmed = "unknown", true
	case claim == "cancel":
		op.State = "cancelled"
	case !s.now().Before(op.Expires):
		op.State = "expired"
	}
	return op, nil
}

// Resolve claims the plan once before any file write. A claim without a
// recorded result is an unknown outcome and may never be executed again.
func (s *Service) Resolve(id, action string, copy func(Operation) string) (Operation, error) {
	if action != "cancel" && action != "confirm" {
		return Operation{}, errors.New("invalid copy decision")
	}
	op, err := s.Get(id)
	if err != nil || op.State != "pending" {
		return op, err
	}
	claimed, err := s.store.Claim(id, action)
	if err != nil {
		return op, err
	}
	if !claimed {
		return s.Get(id)
	}
	if action == "cancel" {
		op.State = "cancelled"
	} else {
		op.Confirmed, op.State = true, "completed"
		if op.Reason = copy(op); op.Reason != "" {
			op.State = "failed"
		}
	}
	if err := s.store.Finish(op); err != nil {
		return s.Get(id)
	}
	return op, nil
}
