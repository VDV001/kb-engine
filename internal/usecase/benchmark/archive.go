package benchmark

import (
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/daniil/kb-engine/internal/domain"
)

// Only the synthetic answer and measurements from bench25/results are embedded.
// Model, requested route and HTTP status were checked for every file at import.
//
//go:embed archive.json
var archiveData []byte

// Archive loads the immutable December reference run without contacting a model.
func Archive() (Run, error) {
	d, err := BuiltinDataset()
	if err != nil {
		return Run{}, err
	}
	if len(d.Tasks) != 100 || d.Version != 1 {
		return Run{}, errors.New("archive requires the original 100 tasks")
	}
	models := []Model{
		{Model: "meta/muse-ember-1.1", Name: "Muse Ember 1.1", Provider: "meta"},
		{Model: "anthropic/claude-haiku-5.5", Name: "Haiku 5.5", Provider: "anthropic"},
		{Model: "deepseek/deepseek-v4.1-flash-1214", Name: "DeepSeek Flash 1214", Provider: "inference-net"},
	}
	for i := range models {
		m := &models[i]
		m.ID = m.Model
		m.Connection = "archive"
		m.Routing = "strict"
		m.Reasoning = "low"
		m.MaxTokens = 1024
	}
	var saved []struct {
		TaskID  int    `json:"taskId"`
		Model   int    `json:"model"`
		Answer  string `json:"answer"`
		Finish  string `json:"finish"`
		Input   int    `json:"input"`
		Output  int    `json:"output"`
		TotalMS int64  `json:"totalMs"`
		USD     string `json:"usd"`
	}
	if err := json.Unmarshal(archiveData, &saved, json.RejectUnknownMembers(true)); err != nil || len(saved) != 300 {
		return Run{}, errors.New("invalid benchmark archive")
	}
	run := Run{ID: "archive", Archived: true, State: Completed, Config: Config{Dataset: d, Models: models, Workers: 1, RequestLimit: 300}}
	for i, s := range saved {
		if s.TaskID != d.Tasks[i/len(models)].ID || s.Model != i%len(models) {
			return Run{}, fmt.Errorf("unexpected archive row %d", i)
		}
		cost, err := domain.ParseDollars(s.USD)
		if err != nil {
			return Run{}, fmt.Errorf("invalid archive cost at row %d", i)
		}
		m := models[s.Model]
		// Result.Provider is reserved for observed providers. FirstMS was never measured.
		run.Results = append(run.Results, Result{TaskID: s.TaskID, ModelID: m.ID, State: Completed, Answer: s.Answer,
			ResponseModel: m.Model, StatusCode: 200, Finish: s.Finish, Input: &s.Input, Output: &s.Output, CostPico: &cost, TotalMS: &s.TotalMS})
	}
	return run, nil
}
