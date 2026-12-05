package filecopy_test

import (
	"errors"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filecopy"
)

type records struct {
	plan        filecopy.Operation
	claim       string
	finishError error
}

func (r *records) Create(op filecopy.Operation) error               { r.plan = op; return nil }
func (r *records) Get(_ string) (filecopy.Operation, string, error) { return r.plan, r.claim, nil }
func (r *records) Claim(_ string, action string) (bool, error) {
	if r.claim != "" {
		return false, nil
	}
	r.claim = action
	return true, nil
}
func (r *records) Finish(op filecopy.Operation) error {
	if r.finishError != nil {
		return r.finishError
	}
	r.plan = op
	return nil
}

func TestCopyConfirmationAndRetry(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name            string
		action          string
		advance         time.Duration
		copyCode        string
		saveError       error
		first, reopened string
		calls           int
	}{
		{"confirmed", "confirm", 0, "", nil, "completed", "completed", 1},
		{"cancelled", "cancel", 0, "", nil, "cancelled", "cancelled", 0},
		{"expired", "confirm", time.Hour, "", nil, "expired", "expired", 0},
		{"changed", "confirm", 0, "source_changed", nil, "failed", "failed", 1},
		{"result not recorded", "confirm", 0, "", errors.New("disk failure"), "unknown", "unknown", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &records{finishError: tt.saveError}
			at := now
			svc := filecopy.New(store, func() time.Time { return at })
			ref := domain.FileRef{Path: "/source/report.pdf", Revision: "rev"}
			op, err := svc.Plan(ref, "folder-id", "/target/report.pdf", "human")
			if err != nil || op.State != "pending" || store.claim != "" {
				t.Fatalf("plan = %+v, %v", op, err)
			}
			at = at.Add(tt.advance)
			calls := 0
			copy := func(filecopy.Operation) string { calls++; return tt.copyCode }
			got, _ := svc.Resolve(op.ID, tt.action, copy)
			if got.State != tt.first || calls != tt.calls {
				t.Fatalf("result = %+v, copy calls = %d", got, calls)
			}
			reopened := filecopy.New(store, func() time.Time { return at })
			got, err = reopened.Resolve(op.ID, "confirm", copy)
			if err != nil || got.State != tt.reopened || calls != tt.calls {
				t.Fatalf("reopened = %+v, %v, copy calls = %d", got, err, calls)
			}
		})
	}
}
