package main

import (
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/benchmark"
)

// accountedCalls projects each comparison receipt directly from its durable run.
// A comparison never appends a second record to the usual usage journal.
func (d *chatDesk) accountedCalls() ([]domain.ModelCall, int, error) {
	calls, bad, err := d.calls.Load()
	if err != nil {
		return nil, bad, err
	}
	runs, err := comparisonStore(d.settings).List()
	if err != nil {
		return nil, bad, err
	}
	for _, run := range runs {
		if !run.Archived && !run.Config.Replay {
			calls = append(calls, comparisonCalls(run)...)
		}
	}
	return calls, bad, nil
}

func comparisonCalls(run benchmark.Run) []domain.ModelCall {
	models := make(map[string]benchmark.Model, len(run.Config.Models))
	for _, model := range run.Config.Models {
		models[model.ID] = model
	}
	var calls []domain.ModelCall
	for _, r := range run.Results {
		if r.State == benchmark.Pending || r.Started.IsZero() {
			continue
		}
		if c, ok := comparisonCall(r, models[r.ModelID]); ok {
			calls = append(calls, c)
		}
	}
	return calls
}

func comparisonCall(row benchmark.Result, model benchmark.Model) (domain.ModelCall, bool) {
	counted := row.Input != nil && row.Output != nil
	var in, out int
	if counted {
		in, out = *row.Input, *row.Output
	}
	var first, total time.Duration
	if row.TotalMS != nil {
		total = time.Duration(*row.TotalMS) * time.Millisecond
	}
	if row.FirstMS != nil {
		first = time.Duration(*row.FirstMS) * time.Millisecond
	}
	call, err := domain.NewModelCall(row.Started, domain.CallBenchmark, model.Model, in, out, counted, first, total, row.State != benchmark.Completed)
	if err != nil {
		return domain.ModelCall{}, false
	}
	if row.CostPico != nil {
		call, err = call.WithCost(*row.CostPico)
	}
	return call.WithDetails(domain.CallDetails{RequestModel: model.Model, ResponseModel: row.ResponseModel,
		Provider: row.Provider, RequestedProvider: model.Provider, FirstTokenUnknown: row.FirstMS == nil}), err == nil
}
