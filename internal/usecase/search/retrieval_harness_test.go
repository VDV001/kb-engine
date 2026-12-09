package search_test

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/search"
)

const (
	retrievalDepth = 10
	recallCutoff   = 3
	rrfConstant    = 60
	cosineCutoff   = 0.50 // Same numeric cutoff as cmd/kbengine/search.go.
)

type retrievalMode string

const (
	lexical  retrievalMode = "lexical"
	semantic retrievalMode = "semantic"
	fused    retrievalMode = "rrf"
)

var retrievalModes = []retrievalMode{lexical, semantic, fused}

type retrievalCase struct {
	name, query, source string
	publicOnly          bool
	idControl           bool
	relevant            []int
}

type retrievalFixture struct {
	entries    []domain.Entry
	private    map[int]bool
	index      search.Index
	embeddings fixtureEmbeddings
	matcher    search.Matcher
	cases      []retrievalCase
}

func (f retrievalFixture) scenario(t testing.TB, name string) retrievalCase {
	t.Helper()
	for _, q := range f.cases {
		if q.name == name {
			return q
		}
	}
	t.Fatalf("missing retrieval scenario %q", name)
	return retrievalCase{}
}

func (f retrievalFixture) retrieve(q retrievalCase, mode retrievalMode) ([]int, error) {
	// The same eligible universe feeds both engines. With a restricted query,
	// removing hits after top-N could hide an eligible result.
	entries, index := f.entries, f.index
	if q.source != "" || q.publicOnly {
		entries = make([]domain.Entry, 0, len(f.entries))
		index.Vectors = make(map[int]search.Vector, len(f.entries))
		for _, entry := range f.entries {
			if (q.source != "" && q.source != entry.Source()) || (q.publicOnly && f.private[entry.ID()]) {
				continue
			}
			entries = append(entries, entry)
			index.Vectors[entry.ID()] = f.index.Vectors[entry.ID()]
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}

	var lexIDs []int
	if mode == lexical || mode == fused {
		found := search.FilterWith(entries, q.query, f.matcher)
		lexIDs = make([]int, min(retrievalDepth, len(found)))
		for i := range lexIDs {
			lexIDs[i] = found[i].ID()
		}
		if mode == lexical || isExactID(q.query) {
			return lexIDs, nil
		}
	}

	hits, err := search.NewSemantic(index, f.embeddings).Search(q.query, retrievalDepth, cosineCutoff)
	if err != nil {
		return nil, err
	}
	semIDs := make([]int, len(hits))
	for i, hit := range hits {
		semIDs[i] = hit.ID
	}
	if mode == semantic {
		return semIDs, nil
	}
	ids := reciprocalRankFusion(lexIDs, semIDs)
	return ids[:min(retrievalDepth, len(ids))], nil
}

func isExactID(query string) bool {
	id, ok := strings.CutPrefix(strings.TrimSpace(query), "#")
	return ok && id != "" && !strings.ContainsFunc(id, func(r rune) bool {
		return r < '0' || r > '9'
	})
}

func reciprocalRankFusion(lex, sem []int) []int {
	scores := make(map[int]float64, len(lex)+len(sem))
	for _, ranked := range [][]int{lex, sem} {
		for i, id := range ranked {
			scores[id] += 1 / float64(rrfConstant+i+1)
		}
	}
	ids := slices.Collect(maps.Keys(scores))
	slices.SortFunc(ids, func(a, b int) int {
		if byScore := cmp.Compare(scores[b], scores[a]); byScore != 0 {
			return byScore
		}
		return cmp.Compare(a, b)
	})
	return ids
}

type evalSummary struct {
	recall1, recall3, mrr3, falseResults3, falseAnswers float64
}

type evalMetrics struct {
	answerable, unanswered, falseAnswers, returned, falseResults int
	recall1, recall3, reciprocalRank                             float64
}

func (m *evalMetrics) add(got, relevant []int) {
	top := got[:min(recallCutoff, len(got))]
	m.returned += len(top)
	if len(relevant) == 0 {
		m.unanswered++
		m.falseResults += len(top)
		if len(top) > 0 {
			m.falseAnswers++
		}
		return
	}
	m.answerable++
	found := 0
	for i, id := range top {
		if !slices.Contains(relevant, id) {
			m.falseResults++
			continue
		}
		if found == 0 {
			m.reciprocalRank += 1 / float64(i+1)
		}
		if i == 0 {
			m.recall1 += 1 / float64(len(relevant))
		}
		found++
	}
	m.recall3 += float64(found) / float64(len(relevant))
}

func (m evalMetrics) summary() evalSummary {
	ratio := func(n float64, d int) float64 {
		if d == 0 {
			return 0
		}
		return n / float64(d)
	}
	return evalSummary{
		recall1:       ratio(m.recall1, m.answerable),
		recall3:       ratio(m.recall3, m.answerable),
		mrr3:          ratio(m.reciprocalRank, m.answerable),
		falseResults3: ratio(float64(m.falseResults), m.returned),
		falseAnswers:  ratio(float64(m.falseAnswers), m.unanswered),
	}
}

type fixtureEmbeddings map[string]search.Vector

func (e fixtureEmbeddings) Embed(query string) (search.Vector, error) {
	v, ok := e[query]
	if !ok {
		return nil, fmt.Errorf("fixture lacks vector for %q", query)
	}
	return v, nil
}

// Scale is intentionally tiny. See docs/evaluations/814-retrieval-rrf.md.
func newRetrievalFixture(t testing.TB) retrievalFixture {
	t.Helper()
	const dimensions = 8
	axis := func(i int) search.Vector {
		v := make(search.Vector, dimensions)
		v[i] = 1
		return v
	}
	idDecoy, forms, typo, paraphrase := axis(0), axis(1), axis(2), axis(3)
	conflict, handover, unrelated, absent := axis(4), axis(5), axis(6), axis(7)
	f := retrievalFixture{
		index:   search.Index{Model: "synthetic-814", Dims: dimensions, Vectors: make(map[int]search.Vector)},
		private: map[int]bool{43: true},
		matcher: search.New(search.Dictionary{
			"кластер": {Same: []string{"кластера", "кластеры"}},
		}),
		embeddings: fixtureEmbeddings{
			"#3": idDecoy, "#999": idDecoy, "#43": handover,
			"кластера": forms, "репликцаия": typo,
			"как пережить остановку узла": paraphrase, "ротация ключ": conflict,
			"приёмка смены": handover, "опыление орхидей": absent,
			"архивирование кластера": {0, 0.60, 0, 0, 0, 0, 0, 0.80},
		},
		cases: []retrievalCase{
			{name: "exact-id", query: "#3", idControl: true, relevant: []int{3}},
			{name: "missing-id", query: "#999", idControl: true},
			{name: "private-id", query: "#43", publicOnly: true, idControl: true},
			{name: "word-forms", query: "кластера", relevant: []int{11, 12}},
			{name: "typo", query: "репликцаия", relevant: []int{21, 22}},
			{name: "paraphrase", query: "как пережить остановку узла", relevant: []int{25}},
			{name: "conflict", query: "ротация ключ", relevant: []int{32, 33}},
			{name: "unscoped", query: "приёмка смены", relevant: []int{41, 42, 43}},
			{name: "source", query: "приёмка смены", source: "runbook", relevant: []int{41, 43}},
			{name: "access", query: "приёмка смены", publicOnly: true, relevant: []int{41, 42}},
			{name: "source-and-access", query: "приёмка смены", source: "runbook", publicOnly: true, relevant: []int{41}},
			{name: "no-answer", query: "опыление орхидей"},
			{name: "no-answer-nearby", query: "архивирование кластера"},
		},
	}
	read, err := domain.NewReadState("read")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		id            int
		title, source string
		vector        search.Vector
	}{
		{3, "Шаблон инвентаризации", "runbook", unrelated},
		{13, "Инвентаризация 3 склада", "wiki", idDecoy},
		{300, "Инвентаризация 300 склада", "wiki", idDecoy},
		{11, "Кластер под нагрузкой", "wiki", forms},
		{12, "Кластеры: управление ресурсами", "runbook", unrelated},
		{21, "Репликация журналов", "runbook", typo},
		{22, "Репликация таблиц", "wiki", unrelated},
		{25, "Резервирование вычислительных машин", "runbook", paraphrase},
		{31, "Ротация ключ: учёт складских замков", "wiki", search.Vector{0, 0, 0, 0, 0.60, 0, 0.80, 0}},
		{32, "Ротация ключей подписи", "runbook", conflict},
		{33, "Периодическая замена криптографических секретов", "wiki", search.Vector{0, 0, 0, 0, 0.80, 0, 0.60, 0}},
		{41, "Приёмка смены: общий регламент", "runbook", search.Vector{0, 0, 0, 0, 0, 0.80, 0.60, 0}},
		{42, "Приёмка смены: памятка из вики", "wiki", handover},
		{43, "Приёмка смены: закрытый регламент", "runbook", handover},
	} {
		e, err := domain.NewEntry(domain.EntryParams{
			ID: d.id, Kind: domain.KindArticle, Title: d.title, Source: d.source,
			ReadState: new(read),
		})
		if err != nil {
			t.Fatalf("fixture entry #%d: %v", d.id, err)
		}
		f.entries = append(f.entries, e)
		f.index.Vectors[d.id] = d.vector
	}
	return f
}
