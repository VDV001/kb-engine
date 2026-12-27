package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/benchmark"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

func TestComparisonDatasetVersionsRemainLocalAndExact(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	a := &App{chat: d, settings: d.settings}
	const original = `{"name":"Синтетика","tasks":[{"id":1,"group":"Числа","prompt":"Назовите целое","answer":9007199254740993}]}`
	if err := a.BenchmarkCheckDataset(original); err != nil {
		t.Fatal(err)
	}
	first, err := a.BenchmarkSaveDataset(original, "")
	if err != nil || first.Version != 1 {
		t.Fatal(first, err)
	}
	const edit = `{"name":"Синтетика","tasks":[{"id":1,"group":"Числа","prompt":"Назовите другое целое","answer":9007199254740995}]}`
	second, err := a.BenchmarkSaveDataset(edit, first.ID)
	if err != nil || second.Version != 2 || first.Hash == second.Hash {
		t.Fatal(second, err)
	}
	const duplicate = `{"name":"Неверный","tasks":[{"id":1,"group":"Числа","prompt":"Задание","answer":null,"answer":0}]}`
	if _, err := a.BenchmarkSaveDataset(duplicate, first.ID); err == nil {
		t.Fatal("принят повтор ключа")
	}
	saved, err := comparisonDataset(d.settings, first.ID, 1)
	if err != nil || saved.Hash != first.Hash || string(saved.Tasks[0].Answer) != "9007199254740993" {
		t.Fatal(saved, err)
	}
}

func TestComparisonHardBudgetRequiresReplay(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	a := &App{chat: d, settings: d.settings}
	archive, err := benchmark.Archive()
	if err != nil {
		t.Fatal(err)
	}
	s := comparisonSelection{DatasetID: archive.Config.Dataset.ID, Version: archive.Config.Dataset.Version,
		ModelIDs: []string{archive.Config.Models[0].ID, archive.Config.Models[1].ID}, RequestLimit: 10, Budget: "0.01"}
	if _, err := a.BenchmarkPrepare(s); !errors.Is(err, errComparisonLiveCap) {
		t.Fatal(err)
	}
	s.Replay = true
	plan, err := a.BenchmarkPrepare(s)
	if err != nil || !plan.Config.Replay || plan.UpperPico == nil || plan.Requests != 10 {
		t.Fatal(plan, err)
	}
}

func TestComparisonUsageCountsEachReceiptAndLeavesMissingCostUnknown(t *testing.T) {
	run := benchmark.Run{
		Config: benchmark.Config{Models: []benchmark.Model{{ID: "a", Model: "vendor/a", Provider: "gateway"}}},
		Results: []benchmark.Result{
			{ModelID: "a", Started: time.Now(), State: benchmark.Completed, Input: new(20), Output: new(4), CostPico: new(int64(100)), TotalMS: new(int64(9))},
			{ModelID: "a", Started: time.Now(), State: benchmark.Failed, Input: new(20), Output: new(0), TotalMS: new(int64(4))},
			{ModelID: "a", State: benchmark.Pending},
		},
	}
	calls := comparisonCalls(run)
	if len(calls) != 2 || calls[0].Purpose() != domain.CallBenchmark || !calls[0].Details().FirstTokenUnknown ||
		!calls[0].Billed() || calls[0].Cost() != 100 || !calls[1].Failed() {
		t.Fatal(calls)
	}
	if cost := usage.PriceCall(calls[1], ownFirst{}); cost.Source != usage.CostUnknown {
		t.Fatal(cost)
	}
}

func TestComparisonReplayNeverReentersSpend(t *testing.T) {
	d, _, _, _ := newTestChatDesk(t)
	store := comparisonStore(d.settings)
	archive, err := benchmark.Archive()
	if err != nil {
		t.Fatal(err)
	}
	cfg := archive.Config
	cfg.Workers, cfg.RequestLimit = 1, 2
	for _, replay := range []bool{true, false} {
		cfg.Replay = replay
		run, err := store.Create(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Drive(t.Context(), run.ID, func(context.Context, benchmark.Request) (benchmark.Result, error) {
			return benchmark.Result{Answer: `{"answer":null}`, StatusCode: 200, CostPico: new(int64(10))}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		calls, _, err := d.accountedCalls()
		if err != nil || len(calls) != 2 || calls[0].Cost() != 10 || calls[1].Cost() != 10 {
			t.Fatal(calls, err)
		}
	}
}
