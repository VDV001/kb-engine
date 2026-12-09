package main

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/usecase/memory"
)

type modelAnswer struct {
	Status    string   `json:"status"`
	Answer    string   `json:"answer"`
	Citations []string `json:"citations"`
}

type tokens struct {
	Input  int `json:"input"`
	Output int `json:"output"`
}

type resultRow struct {
	Case           evalCase    `json:"case"`
	Variant        string      `json:"variant"`
	Query          string      `json:"retrieval_query,omitempty"`
	RetrievedIDs   []string    `json:"retrieved_ids"`
	SuppliedIDs    []string    `json:"supplied_ids"`
	CitedIDs       []string    `json:"cited_ids"`
	RawResponse    string      `json:"raw_response"`
	ResponseStatus string      `json:"response_status,omitempty"`
	ResponseError  string      `json:"response_error,omitempty"`
	Quality        bool        `json:"quality_passed"`
	EvidencePassed bool        `json:"evidence_passed"`
	EvidenceGold   modelAnswer `json:"evidence_gold"`
	SourceSupport  *bool       `json:"source_supported"`
	Abstained      *bool       `json:"abstained"`
	Tokens         *tokens     `json:"tokens"`
}

type armSummary struct {
	Variant          string `json:"variant"`
	Trials           int    `json:"trials"`
	QualityPassed    int    `json:"quality_passed"`
	EvidencePassed   int    `json:"evidence_passed"`
	SourceAssessed   int    `json:"source_support_assessed"`
	SourceSupported  int    `json:"source_supported"`
	Abstained        int    `json:"abstained"`
	InvalidResponses int    `json:"invalid_responses"`
	UsageCounted     int    `json:"usage_counted"`
	ObservedTokens   tokens `json:"observed_tokens"`
}

type provenance struct {
	Kind           string          `json:"kind"`
	DatasetSHA256  string          `json:"dataset_sha256"`
	RetrievalMode  memory.FindMode `json:"retrieval_mode"`
	RetrievalLimit int             `json:"retrieval_limit"`
}

type trialPlan struct {
	provenance
	Trials []trial `json:"trials"`
}

type report struct {
	provenance
	Model        string       `json:"model"`
	Endpoint     string       `json:"endpoint"`
	Temperature  *float64     `json:"temperature"`
	MaxTokens    int          `json:"max_tokens"`
	Stream       bool         `json:"stream"`
	Instructions string       `json:"system_instructions"`
	Rows         []resultRow  `json:"rows"`
	Summary      []armSummary `json:"summary"`
}

func describeRun(kind string) provenance {
	return provenance{
		Kind: kind, DatasetSHA256: fmt.Sprintf("%x", sha256.Sum256(datasetJSON)),
		RetrievalMode: memory.ModeText, RetrievalLimit: memory.DefaultFindLimit,
	}
}

func evaluate(ctx context.Context, trials []trial, client llm.Client) (report, error) {
	out := report{
		provenance: describeRun("model_evaluation"), Model: client.Model, Endpoint: client.BaseURL,
		Temperature: client.Temperature, MaxTokens: client.MaxTokens, Instructions: instructions,
	}
	sums := make(map[string]*armSummary, len(variants))
	for _, variant := range variants {
		sums[variant] = &armSummary{Variant: variant}
	}
	for _, tr := range trials {
		msgs, err := tr.messages()
		if err != nil {
			return report{}, err
		}
		reply, err := client.Complete(ctx, msgs, nil)
		if err != nil {
			return report{}, fmt.Errorf("%s/%s: %w", tr.Case.ID, tr.Variant, err)
		}
		row := grade(tr.Case, reply.Content, documentIDs(tr.Documents))
		row.Variant, row.Query, row.RetrievedIDs = tr.Variant, tr.Query, tr.RetrievedIDs
		if reply.Usage.Counted {
			row.Tokens = &tokens{Input: reply.Usage.In, Output: reply.Usage.Out}
		}
		sums[row.Variant].add(row)
		out.Rows = append(out.Rows, row)
	}
	for _, variant := range variants {
		out.Summary = append(out.Summary, *sums[variant])
	}
	return out, nil
}

func grade(item evalCase, raw string, supplied []string) resultRow {
	row := resultRow{Case: item, RawResponse: raw, SuppliedIDs: supplied, EvidenceGold: evidenceGold(item, supplied)}
	answer, err := parseAnswer(raw)
	row.CitedIDs, row.ResponseStatus = answer.Citations, answer.Status
	if err != nil {
		row.ResponseError = err.Error()
		return row
	}
	row.Abstained = new(answer.Status != "answered")
	row.Quality = matchesAnswer(answer, item.Gold)
	row.EvidencePassed = matchesAnswer(answer, row.EvidenceGold) && sameIDs(answer.Citations, row.EvidenceGold.Citations)
	if answer.Status == "insufficient" && len(answer.Citations) == 0 {
		return row // no claim or conflict to attribute
	}
	row.SourceSupport = new(row.EvidencePassed && answer.Status != "insufficient")
	return row
}

func matchesAnswer(got, want modelAnswer) bool {
	return got.Status == want.Status && strings.TrimSpace(got.Answer) == want.Answer
}

func evidenceGold(item evalCase, supplied []string) modelAnswer {
	for _, expected := range append([]modelAnswer{item.Gold}, item.PartialEvidence...) {
		if !slices.ContainsFunc(expected.Citations, func(id string) bool { return !slices.Contains(supplied, id) }) {
			return expected
		}
	}
	return modelAnswer{Status: "insufficient", Citations: []string{}}
}

func parseAnswer(raw string) (modelAnswer, error) {
	var wire struct {
		Status    *string   `json:"status"`
		Answer    *string   `json:"answer"`
		Citations *[]string `json:"citations"`
	}
	if err := json.Unmarshal([]byte(raw), &wire, json.RejectUnknownMembers(true)); err != nil {
		return modelAnswer{}, err
	}
	if wire.Status == nil || wire.Answer == nil || wire.Citations == nil {
		return modelAnswer{}, errors.New("status, answer, and citations must be present and non-null")
	}
	answer := modelAnswer{Status: *wire.Status, Answer: *wire.Answer, Citations: *wire.Citations}
	if !validAnswer(answer) {
		return answer, errors.New("invalid status or answer for status")
	}
	return answer, nil
}

func (s *armSummary) add(row resultRow) {
	s.Trials++
	if row.Quality {
		s.QualityPassed++
	}
	if row.EvidencePassed {
		s.EvidencePassed++
	}
	if row.SourceSupport != nil {
		s.SourceAssessed++
		if *row.SourceSupport {
			s.SourceSupported++
		}
	}
	if row.Abstained != nil && *row.Abstained {
		s.Abstained++
	}
	if row.ResponseError != "" {
		s.InvalidResponses++
	}
	if row.Tokens != nil {
		s.UsageCounted++
		s.ObservedTokens.Input += row.Tokens.Input
		s.ObservedTokens.Output += row.Tokens.Output
	}
}
