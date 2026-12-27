package benchmark

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func executionFixture(t *testing.T, count, workers int) Config {
	t.Helper()
	d, err := BuiltinDataset()
	if err != nil {
		t.Fatal(err)
	}
	return Config{Dataset: d, Workers: workers, RequestLimit: count,
		Models: []Model{{ID: "a", Model: "vendor/a", UpperPico: new(int64(100))},
			{ID: "b", Model: "vendor/b", UpperPico: new(int64(100))},
			{ID: "c", Model: "vendor/c", UpperPico: new(int64(100))}}}
}

func TestDVKRunnerSchedules300DistinctPairs(t *testing.T) {
	cfg := executionFixture(t, 300, 1)
	s := Store{Dir: t.TempDir()}
	run, err := s.Create(cfg)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = s.Drive(t.Context(), run.ID, func(_ context.Context, req Request) (Result, error) {
		task, model := n/3, (n%3+n/3)%3
		if req.Prompt != cfg.Dataset.Tasks[task].Prompt || req.System != SystemPrompt || req.Model.ID != cfg.Models[model].ID {
			t.Errorf("позиция %d: модель %q", n, req.Model.ID)
		}
		n++
		return Result{Answer: `{"answer":0}`, StatusCode: 200, CostPico: new(int64(1))}, nil
	})
	got, readErr := s.Load(run.ID)
	if err != nil || readErr != nil || n != 300 || got.State != Completed || len(got.Results) != 300 {
		t.Fatal(n, got.State, err, readErr)
	}
}

func TestDVKRunnerLimitPersistsAcrossWorkersAndResume(t *testing.T) {
	cfg := executionFixture(t, 10, 4)
	cfg.BudgetPico = new(int64(1000))
	s := Store{Dir: t.TempDir()}
	run, err := s.Create(cfg)
	if err != nil {
		t.Fatal(err)
	}
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var n atomic.Int64
	send := func(context.Context, Request) (Result, error) {
		if n.Add(1) == 1 {
			close(started)
		}
		<-release
		return Result{}, errors.New("синтетический обрыв")
	}
	go func() { finished <- s.Drive(t.Context(), run.ID, send) }()
	select {
	case <-started:
	case err := <-finished:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("транспорт не запустился")
	}
	if err := s.Drive(t.Context(), run.ID, send); err == nil {
		t.Fatal("параллельный запуск получил аренду")
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if err := (Store{Dir: s.Dir}).Drive(t.Context(), run.ID, send); err != nil || n.Load() != 10 {
		t.Fatal(n.Load(), err)
	}
	got, err := s.Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	unknown := 0
	for _, row := range got.Results {
		if row.State == Unknown && row.CostPico == nil {
			unknown++
		}
	}
	if unknown != 10 {
		t.Fatal(unknown)
	}
}

func TestDVKRunnerBudgetAndFileFailure(t *testing.T) {
	for _, tc := range []struct {
		cap, upper int64
		calls      int
	}{
		{100, 100, 1}, {99, 100, 0}, {0, 100, 0}, {0, 0, 2},
	} {
		cfg := executionFixture(t, 2, 1)
		cfg.BudgetPico = new(tc.cap)
		for i := range cfg.Models {
			cfg.Models[i].UpperPico = new(tc.upper)
		}
		s := Store{Dir: t.TempDir()}
		run, err := s.Create(cfg)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		err = s.Drive(t.Context(), run.ID, func(context.Context, Request) (Result, error) {
			calls++
			return Result{Answer: `{"answer":0}`, StatusCode: 200}, nil
		})
		if err != nil || calls != tc.calls {
			t.Fatal(tc, calls, err)
		}
	}
	cfg := executionFixture(t, 2, 1)
	s := Store{Dir: t.TempDir()}
	run, err := s.Create(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path, backup := filepath.Join(s.Dir, run.ID+".json"), filepath.Join(s.Dir, "reservation")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = s.Drive(ctx, run.ID, func(context.Context, Request) (Result, error) {
		if err := os.Rename(path, backup); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Error(err)
		}
		cancel()
		return Result{Answer: `{"answer":0}`}, nil
	})
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("отмена скрыла ошибку записи", err)
	}
	if err := os.Rename(path, filepath.Join(s.Dir, "blocked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	err = s.Drive(t.Context(), run.ID, func(_ context.Context, req Request) (Result, error) {
		if req.Model.ID == "a" {
			t.Error("повторная отправка зарезервированной пары")
		}
		return Result{Answer: `{"answer":0}`}, nil
	})
	got, readErr := s.Load(run.ID)
	if err != nil || readErr != nil || got.Results[0].State != Unknown || got.Results[1].State != Completed {
		t.Fatal(err, readErr, got.Results[:2])
	}
}

func TestDVKRunnerStopsOnConfirmedRouteConflict(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	run, err := s.Create(executionFixture(t, 3, 1))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = s.Drive(t.Context(), run.ID, func(context.Context, Request) (Result, error) {
		n++
		return Result{StatusCode: 200, Halt: true, Reason: "другой маршрут"}, errors.New("route conflict")
	})
	got, readErr := s.Load(run.ID)
	if err != nil || readErr != nil || n != 1 || got.State != "paused" || got.Results[0].State != Unknown {
		t.Fatal(n, got.State, err, readErr)
	}
}

func TestDVKRunnerShowsOverrunOnLastInFlightPair(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	cfg := executionFixture(t, 3, 3)
	cfg.BudgetPico = new(int64(300))
	run, err := s.Create(cfg)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var started atomic.Int64
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = s.Drive(ctx, run.ID, func(ctx context.Context, req Request) (Result, error) {
		if started.Add(1) == 3 {
			close(release)
		}
		select {
		case <-release:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
		cost := int64(100)
		if req.Model.ID == "c" {
			cost++
		}
		return Result{Answer: `{"answer":0}`, StatusCode: 200, CostPico: &cost}, nil
	})
	got, readErr := s.Load(run.ID)
	if err != nil || readErr != nil || got.State != "paused" || got.Reason != "ответ превысил денежный резерв" {
		t.Fatal(got.State, got.Reason, err, readErr)
	}
}

func TestDVKDatasetRejectsUnscorableNumericReference(t *testing.T) {
	for _, value := range []string{"1e4097", `{"nested":[1e4097]}`} {
		raw := `{"name":"Проверка","tasks":[{"id":1,"group":"Числа","prompt":"Дай число","answer":` + value + `}]}`
		if _, err := DecodeDataset([]byte(raw)); err == nil {
			t.Fatal("принят эталон вне диапазона", value)
		}
	}
}
