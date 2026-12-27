package benchmark

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

func runnerConfig(tasks, models int) Config {
	cfg := Config{
		Dataset: Dataset{Name: "runner", ID: "test", Version: 1},
		Workers: 2, RequestLimit: tasks * models, Stream: true, ConnectionScope: "local-only",
	}
	for i := range tasks {
		cfg.Dataset.Tasks = append(cfg.Dataset.Tasks, Task{
			ID: i + 1, Group: "test", Prompt: fmt.Sprintf("p%d", i+1), Answer: []byte(`"secret"`),
		})
	}
	for i := range models {
		id := fmt.Sprintf("m%d", i)
		cfg.Models = append(cfg.Models, Model{ID: id, Model: id, MaxTokens: 32, UpperPico: new(int64(10))})
	}
	return cfg
}

func createRunner(t *testing.T, cfg Config) (Store, string) {
	t.Helper()
	s := Store{Dir: t.TempDir()}
	run, err := s.Create(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s, run.ID
}

func loadRunner(t *testing.T, s Store, id string) Run {
	t.Helper()
	run, err := s.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func seedRunner(t *testing.T, s Store, run Run) {
	t.Helper()
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := saveRun(root, run.ID+".json", &run); err != nil {
		t.Fatal(err)
	}
}

func TestRunMatrix(t *testing.T) {
	cfg := runnerConfig(100, 3)
	cfg.Workers = 4
	s, id := createRunner(t, cfg)
	cfg.Dataset.Tasks[0].Prompt = "mutated"
	cfg.Models[0].ID = "changed"
	runs, err := s.List()
	if err != nil || len(runs) != 1 || runs[0].State != Pending || runs[0].Config.ConnectionScope != "local-only" {
		t.Fatalf("list: %v, %d runs", err, len(runs))
	}
	for _, row := range runs[0].Results {
		if row.State != Pending || !row.Started.IsZero() {
			t.Fatalf("created active row: %+v", row)
		}
	}
	var mu sync.Mutex
	seen := map[string]int{}
	send := func(_ context.Context, r Request) (Result, error) {
		if r.System != SystemPrompt || !r.Stream || r.Model.UpperPico != nil || r.Model.MaxTokens != 32 {
			t.Errorf("unexpected request: %+v", r)
		}
		key := r.Prompt + "/" + r.Model.Model
		mu.Lock()
		seen[key]++
		mu.Unlock()
		return Result{TaskID: 777, ModelID: "forged", Answer: key, StatusCode: 200,
			ResponseModel: "remote", TotalMS: new(int64(3)), CostPico: new(int64(1))}, nil
	}
	for range 2 {
		if err := s.Drive(t.Context(), id, send); err != nil {
			t.Fatal(err)
		}
	}
	run := loadRunner(t, s, id)
	if len(seen) != 300 || len(run.Results) != 300 || run.State != Completed {
		t.Fatalf("unique=%d rows=%d state=%s", len(seen), len(run.Results), run.State)
	}
	for _, row := range run.Results {
		key := fmt.Sprintf("p%d/%s", row.TaskID, row.ModelID)
		if seen[key] != 1 || row.Answer != key || row.State != Completed || row.Started.IsZero() ||
			row.ResponseModel != "remote" || row.TotalMS == nil || *row.TotalMS != 3 {
			t.Fatalf("wrong assignment %s: %+v", key, row)
		}
	}
}

func TestRunRotationAndCountRestart(t *testing.T) {
	cfg := runnerConfig(4, 3)
	cfg.Workers, cfg.RequestLimit = 1, 10
	s, id := createRunner(t, cfg)
	order := make(chan string, 12)
	send := func(_ context.Context, r Request) (Result, error) {
		order <- r.Prompt + r.Model.ID
		return Result{}, nil
	}
	for range 2 {
		if err := s.Drive(t.Context(), id, send); err != nil {
			t.Fatal(err)
		}
	}
	close(order)
	var got []string
	for key := range order {
		got = append(got, key)
	}
	want := []string{"p1m0", "p1m1", "p1m2", "p2m1", "p2m2", "p2m0", "p3m2", "p3m0", "p3m1", "p4m0"}
	if !slices.Equal(got, want) {
		t.Fatalf("order %v", got)
	}
}

func TestRunConcurrentExactLimitsAndLease(t *testing.T) {
	for _, hard := range []bool{false, true} {
		t.Run(fmt.Sprintf("budget=%t", hard), func(t *testing.T) {
			cfg := runnerConfig(6, 3)
			cfg.Workers = 3
			if hard {
				cfg.BudgetPico = new(int64(100))
			} else {
				cfg.RequestLimit = 10
			}
			s, id := createRunner(t, cfg)
			entered := make(chan struct{}, 18)
			release := make(chan struct{})
			var calls atomic.Int32
			send := func(ctx context.Context, r Request) (Result, error) {
				calls.Add(1)
				entered <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return Result{}, ctx.Err()
				}
				return Result{CostPico: new(int64(10))}, nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.Drive(ctx, id, send) }()
			for range cfg.Workers {
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			other := Store{Dir: s.Dir}
			if err := other.Drive(ctx, id, send); !errors.Is(err, filelock.ErrBusy) {
				t.Fatalf("concurrent click: %v", err)
			}
			run := loadRunner(t, s, id)
			for i, row := range run.Results {
				if (i < cfg.Workers) != (row.State == Reserved) {
					t.Fatalf("reservation %d: %s", i, row.State)
				}
			}
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if err := other.Drive(ctx, id, send); err != nil {
				t.Fatal(err)
			}
			run = loadRunner(t, s, id)
			if calls.Load() != 10 || run.State != runPaused || run.Reason == "" {
				t.Fatalf("count=%d state=%s reason=%q", calls.Load(), run.State, run.Reason)
			}
		})
	}
}

func TestRunCostAccounting(t *testing.T) {
	for _, tc := range []struct {
		name          string
		budget, upper int64
		cost          *int64
		want          int32
	}{
		{"free", 0, 0, new(int64(0)), 3},
		{"zero", 0, 1, nil, 0},
		{"known frees remainder", 10, 10, new(int64(0)), 3},
		{"missing holds", 10, 10, nil, 1},
		{"negative cannot credit", 10, 10, new(int64(-5)), 1},
		{"overrun stops even with room", 50, 10, new(int64(11)), 1},
		{"no wrap", math.MaxInt64, math.MaxInt64, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := runnerConfig(2, 2)
			cfg.RequestLimit = 3
			cfg.Workers = 1
			cfg.BudgetPico = new(tc.budget)
			for i := range cfg.Models {
				cfg.Models[i].UpperPico = new(tc.upper)
			}
			s, id := createRunner(t, cfg)
			var calls atomic.Int32
			for range 2 {
				err := s.Drive(t.Context(), id, func(context.Context, Request) (Result, error) {
					calls.Add(1)
					return Result{CostPico: tc.cost}, nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if calls.Load() != tc.want {
				t.Fatalf("got %d calls, want %d", calls.Load(), tc.want)
			}
			if tc.name == "overrun stops even with room" && *loadRunner(t, s, id).Results[0].CostPico != 11 {
				t.Fatal("actual cost was lost")
			}
		})
	}
}

func TestRunConcurrentOverrun(t *testing.T) {
	cfg := runnerConfig(2, 2)
	cfg.BudgetPico = new(int64(100))
	s, id := createRunner(t, cfg)
	var calls atomic.Int32
	for range 2 {
		err := s.Drive(t.Context(), id, func(_ context.Context, r Request) (Result, error) {
			calls.Add(1)
			return Result{Answer: r.Model.ID, CostPico: new(int64(11))}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	run := loadRunner(t, s, id)
	if calls.Load() != 2 || run.Results[0].Answer != "m0" || run.Results[1].Answer != "m1" ||
		run.State != runPaused || run.Results[2].State != Pending {
		t.Fatalf("overrun: %+v", run.Results)
	}
}

func TestRunCancellationAndExplicitResume(t *testing.T) {
	cfg := runnerConfig(2, 2)
	cfg.BudgetPico = new(int64(30))
	s, id := createRunner(t, cfg)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	both := make(chan struct{})
	var calls atomic.Int32
	err := s.Drive(ctx, id, func(ctx context.Context, r Request) (Result, error) {
		if calls.Add(1) == 2 {
			close(both)
		}
		<-both
		if r.Model.ID == "m0" {
			cancel()
			return Result{Answer: "received", StatusCode: 200, CostPico: new(int64(10))}, nil
		}
		<-ctx.Done()
		return Result{Answer: "partial", TotalMS: new(int64(8)), CostPico: new(int64(0))}, ctx.Err()
	})
	run := loadRunner(t, s, id)
	if !errors.Is(err, context.Canceled) || run.State != runPaused || run.Results[0].State != Completed ||
		run.Results[0].Answer != "received" || run.Results[1].State != Unknown || run.Results[1].Answer != "partial" ||
		run.Results[1].TotalMS == nil || *run.Results[1].TotalMS != 8 || calls.Load() != 2 {
		t.Fatalf("cancel: %v, %+v", err, run.Results)
	}
	err = s.Drive(t.Context(), id, func(_ context.Context, r Request) (Result, error) {
		if r.Prompt != "p2" || r.Model.ID != "m1" {
			t.Errorf("unexpected resume request: %s", r.Prompt)
		}
		return Result{StatusCode: 429, Provider: "fake", CostPico: new(int64(10))}, errors.New("remote")
	})
	run = loadRunner(t, s, id)
	if err != nil || run.Results[3].State != Failed || run.Results[3].StatusCode != 429 ||
		run.Results[3].Provider != "fake" || run.Results[2].State != Pending {
		t.Fatalf("resume: %v, %+v", err, run.Results)
	}
}

func TestRunRemoteStatusPausesUntilExplicitResume(t *testing.T) {
	for _, code := range []int{401, 403, 429} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			cfg := runnerConfig(2, 2)
			cfg.Workers = 1
			s, id := createRunner(t, cfg)
			var calls atomic.Int32
			err := s.Drive(t.Context(), id, func(context.Context, Request) (Result, error) {
				calls.Add(1)
				return Result{StatusCode: code, Provider: "fake"}, nil
			})
			run := loadRunner(t, s, id)
			if err != nil || calls.Load() != 1 || run.State != runPaused || run.Results[0].State != Failed ||
				run.Results[0].StatusCode != code || run.Results[1].State != Pending {
				t.Fatalf("provider pause: %v, %+v", err, run.Results)
			}
			err = s.Drive(t.Context(), id, func(_ context.Context, r Request) (Result, error) {
				if r.Prompt == "p1" && r.Model.ID == "m0" {
					t.Error("retried a failed pair")
				}
				calls.Add(1)
				return Result{StatusCode: 200, Answer: "ok"}, nil
			})
			if err != nil || calls.Load() != 4 || loadRunner(t, s, id).Results[0].StatusCode != code {
				t.Fatalf("resume: %v, calls=%d", err, calls.Load())
			}
		})
	}
}

func TestRunCrashRecovery(t *testing.T) {
	cfg := runnerConfig(2, 2)
	cfg.RequestLimit = 3
	cfg.BudgetPico = new(int64(20))
	s, id := createRunner(t, cfg)
	run := loadRunner(t, s, id)
	run.Results[0].State, run.Results[0].Started = Reserved, time.Now().UTC()
	seedRunner(t, s, run)
	var calls atomic.Int32
	for range 2 {
		err := s.Drive(t.Context(), id, func(_ context.Context, r Request) (Result, error) {
			calls.Add(1)
			snapshot, err := s.Load(id)
			if err != nil || r.Model.ID != "m1" || r.Prompt != "p1" || snapshot.Results[0].State != Unknown || snapshot.Results[1].State != Reserved {
				t.Errorf("before send: %v %s %+v", err, r.Prompt, snapshot.Results)
			}
			return Result{StatusCode: 200, CostPico: new(int64(0))}, errors.New("lost body")
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	run = loadRunner(t, s, id)
	if calls.Load() != 1 || run.Results[1].State != Unknown || run.Results[2].State != Pending {
		t.Fatalf("lost hold: %+v", run.Results)
	}
}

func TestRunWriteFailure(t *testing.T) {
	for _, after := range []bool{false, true} {
		t.Run(fmt.Sprintf("afterSend=%t", after), func(t *testing.T) {
			cfg := runnerConfig(1, 2)
			cfg.Workers = 1
			s, id := createRunner(t, cfg)
			lock := filepath.Join(s.Dir, id+".json"+filelock.Suffix)
			block := func() error {
				if err := os.Rename(lock, lock+".saved"); err != nil {
					return err
				}
				return os.Mkdir(lock, 0o700)
			}
			if !after {
				if err := block(); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int32
			err := s.Drive(t.Context(), id, func(context.Context, Request) (Result, error) {
				calls.Add(1)
				if err := block(); err != nil {
					t.Error(err)
				}
				return Result{Answer: "lost"}, nil
			})
			var want int32
			if after {
				want = 1
			}
			if err == nil || calls.Load() != want {
				t.Fatalf("write failure: %v, calls=%d", err, calls.Load())
			}
			if err := os.Rename(lock, lock+".blocked"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(lock+".saved", lock); err != nil {
				t.Fatal(err)
			}
			if after {
				err = s.Drive(t.Context(), id, func(_ context.Context, r Request) (Result, error) {
					if r.Model.ID != "m1" {
						t.Errorf("resent %q", r.Prompt)
					}
					return Result{}, nil
				})
				if err != nil || loadRunner(t, s, id).Results[0].State != Unknown {
					t.Fatalf("restart after write failure: %v", err)
				}
			}
		})
	}
}

func TestRunRejectUnsafeConfigAndPaths(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, mutate := range []func(*Config){
		func(c *Config) { c.Models[0].UpperPico = nil },
		func(c *Config) { c.Models[0].UpperPico = new(int64(-1)) },
		func(c *Config) { c.Models[0].Unavailable = "unsupported" },
		func(c *Config) { c.Models[1].ID = c.Models[0].ID },
		func(c *Config) { c.BudgetPico = new(int64(-1)) },
		func(c *Config) { c.RequestLimit = 0 },
		func(c *Config) { c.Workers = 0 },
	} {
		cfg := runnerConfig(2, 2)
		cfg.BudgetPico = new(int64(10))
		mutate(&cfg)
		if _, err := s.Create(cfg); err == nil {
			t.Fatal("accepted invalid config")
		}
		run, err := s.Create(runnerConfig(2, 2))
		if err != nil {
			t.Fatal(err)
		}
		run.Config = cfg
		seedRunner(t, s, run)
		if err := s.Drive(t.Context(), run.ID, unexpectedRunSend); err == nil {
			t.Fatal("executed invalid config")
		}
	}
	for _, id := range []string{"", "..", "../run", "/tmp/run", "a/b", `a\b`, "x.json", "."} {
		if _, err := s.Load(id); err == nil {
			t.Fatalf("loaded unsafe ID %q", id)
		}
		if err := s.Drive(t.Context(), id, unexpectedRunSend); err == nil {
			t.Fatalf("drove unsafe ID %q", id)
		}
	}
}

func unexpectedRunSend(context.Context, Request) (Result, error) {
	panic("unexpected transport call")
}
