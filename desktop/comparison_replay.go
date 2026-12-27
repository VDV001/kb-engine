package main

import (
	"context"
	"errors"
	"slices"

	"github.com/daniil/kb-engine/internal/usecase/benchmark"
)

var errComparisonReplayDataset = errors.New("для повтора архива выберите исходный набор из 100 заданий")

func comparisonReplayModels(ds benchmark.Dataset, ids []string) ([]benchmark.Model, error) {
	archive, err := benchmark.Archive()
	if err != nil {
		return nil, err
	}
	if ds.Hash != archive.Config.Dataset.Hash {
		return nil, errComparisonReplayDataset
	}
	models := make([]benchmark.Model, 0, len(ids))
	used := map[string]bool{}
	for _, id := range ids {
		i := slices.IndexFunc(archive.Config.Models, func(m benchmark.Model) bool { return m.ID == id })
		if used[id] || i < 0 {
			return nil, errors.New("выберите разные модели из архива")
		}
		used[id] = true
		m := archive.Config.Models[i]
		m.UpperPico = archiveCostCeiling(archive.Results, id)
		models = append(models, m)
	}
	return models, nil
}

func archiveCostCeiling(rows []benchmark.Result, id string) *int64 {
	var upper int64
	for _, r := range rows {
		if r.ModelID != id {
			continue
		}
		if r.CostPico == nil {
			return nil
		}
		upper = max(upper, *r.CostPico)
	}
	return &upper
}

func comparisonReplayTransport(ds benchmark.Dataset) (benchmark.Transport, error) {
	archive, err := benchmark.Archive()
	if err != nil {
		return nil, err
	}
	if ds.Hash != archive.Config.Dataset.Hash {
		return nil, errComparisonReplayDataset
	}
	prompts := make(map[string]int, len(ds.Tasks))
	for _, task := range ds.Tasks {
		prompts[task.Prompt] = task.ID
	}
	byTask := make(map[int]map[string]benchmark.Result)
	for _, r := range archive.Results {
		if byTask[r.TaskID] == nil {
			byTask[r.TaskID] = make(map[string]benchmark.Result)
		}
		byTask[r.TaskID][r.ModelID] = r
	}
	return func(ctx context.Context, req benchmark.Request) (benchmark.Result, error) {
		if err := ctx.Err(); err != nil {
			return benchmark.Result{}, err
		}
		r, ok := byTask[prompts[req.Prompt]][req.Model.ID]
		if !ok {
			return benchmark.Result{}, errors.New("ответ не найден в архиве")
		}
		return r, nil
	}, nil
}
