package search_test

import (
	"slices"
	"testing"
)

func TestRetrievalEvalRRF(t *testing.T) {
	for _, tc := range []struct {
		name           string
		lex, sem, want []int
	}{
		{"agreement beats either first place", []int{8, 6, 4}, []int{9, 6, 5}, []int{6, 8, 9, 4, 5}},
		{"equal scores use ID", []int{9, 8}, []int{6, 7}, []int{6, 9, 7, 8}},
		{"empty", nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reciprocalRankFusion(tc.lex, tc.sem); !slices.Equal(got, tc.want) {
				t.Fatalf("RRF = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRetrievalEvalMetrics(t *testing.T) {
	m := evalMetrics{}
	m.add([]int{2, 1, 3, 4}, []int{1, 3, 4})
	m.add([]int{9}, []int{8})
	m.add([]int{5}, nil)
	m.add(nil, nil)
	if got, want := m.summary(), (evalSummary{
		recall3: (2.0 / 3) / 2, mrr3: 0.25, falseResults3: 3.0 / 5, falseAnswers: 0.5,
	}); got != want {
		t.Fatalf("summary = %+v, want %+v", got, want)
	}
	if got := (evalMetrics{}).summary(); got != (evalSummary{}) {
		t.Fatalf("empty summary = %+v", got)
	}
}

// These controls depend on deliberately competitive out-of-scope entries.
// The unscoped case proves they would otherwise be returned by every mode.
func TestRetrievalEvalControls(t *testing.T) {
	eval := newRetrievalFixture(t)
	for _, tc := range []struct {
		name string
		mode retrievalMode
		want []int
	}{
		{"exact-id", lexical, []int{3}},
		{"exact-id", semantic, []int{13, 300}},
		{"exact-id", fused, []int{3}},
		{"missing-id", fused, nil},
		{"private-id", fused, nil},
	} {
		got, err := eval.retrieve(eval.scenario(t, tc.name), tc.mode)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s/%s = %v, %v; want %v", tc.name, tc.mode, got, err, tc.want)
		}
	}
	for _, mode := range retrievalModes {
		for _, tc := range []struct {
			name             string
			include, exclude []int
		}{
			{"unscoped", []int{41, 42, 43}, nil},
			{"source", []int{41, 43}, []int{42}},
			{"access", []int{41, 42}, []int{43}},
			{"source-and-access", []int{41}, []int{42, 43}},
		} {
			got, err := eval.retrieve(eval.scenario(t, tc.name), mode)
			if err != nil {
				t.Fatalf("%s/%s: %v", tc.name, mode, err)
			}
			for _, id := range tc.include {
				if !slices.Contains(got, id) {
					t.Errorf("%s/%s = %v; missing #%d", tc.name, mode, got, id)
				}
			}
			for _, id := range tc.exclude {
				if slices.Contains(got, id) {
					t.Errorf("%s/%s = %v; includes out-of-scope #%d", tc.name, mode, got, id)
				}
			}
		}
	}
}

func TestRetrievalEvaluation(t *testing.T) {
	f := newRetrievalFixture(t)
	totals := make(map[retrievalMode]evalMetrics, len(retrievalModes))
	for _, q := range f.cases {
		t.Logf("%s %q relevant=%v id_control=%t", q.name, q.query, q.relevant, q.idControl)
		for _, mode := range retrievalModes {
			got, err := f.retrieve(q, mode)
			if err != nil {
				t.Fatalf("%s/%s: %v", q.name, mode, err)
			}
			t.Logf("  %s top%d=%v", mode, recallCutoff, got[:min(recallCutoff, len(got))])
			if !q.idControl {
				m := totals[mode]
				m.add(got, q.relevant)
				totals[mode] = m
			}
		}
	}
	for _, mode := range retrievalModes {
		m := totals[mode]
		s := m.summary()
		t.Logf("%s Recall@1=%.4f Recall@3=%.4f MRR@3=%.4f false-results@3=%d/%d (%.4f) false-answers=%d/%d (%.4f) answerable=%d",
			mode, s.recall1, s.recall3, s.mrr3, m.falseResults, m.returned, s.falseResults3,
			m.falseAnswers, m.unanswered, s.falseAnswers, m.answerable)
	}
}

func BenchmarkRetrievalEvaluation(b *testing.B) {
	f := newRetrievalFixture(b)
	for _, mode := range retrievalModes {
		b.Run(string(mode), func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				q := f.cases[i%len(f.cases)]
				if _, err := f.retrieve(q, mode); err != nil {
					b.Fatalf("%s: %v", q.name, err)
				}
				i++
			}
		})
	}
}
