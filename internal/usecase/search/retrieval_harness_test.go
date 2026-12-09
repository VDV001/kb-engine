package search_test

import "testing"

type retrievalMode string

const (
	lexical  retrievalMode = "lexical"
	semantic retrievalMode = "semantic"
	fused    retrievalMode = "rrf"
)

var retrievalModes = []retrievalMode{lexical, semantic, fused}

type retrievalCase struct{}
type retrievalFixture struct{}

func newRetrievalFixture(t testing.TB) retrievalFixture                     { return retrievalFixture{} }
func (f retrievalFixture) scenario(t testing.TB, name string) retrievalCase { return retrievalCase{} }
func (f retrievalFixture) retrieve(q retrievalCase, mode retrievalMode) ([]int, error) {
	return nil, nil
}

func reciprocalRankFusion(lex, sem []int) []int { return nil }

type evalSummary struct {
	recall1, recall3, mrr3, falseResults3, falseAnswers float64
}
type evalMetrics struct{}

func (m *evalMetrics) add(got, relevant []int) {}
func (m evalMetrics) summary() evalSummary     { return evalSummary{} }
