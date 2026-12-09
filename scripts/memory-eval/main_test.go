package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPairedEvaluation(t *testing.T) {
	trials, err := prepare(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(trials) != 15 {
		t.Fatalf("got %d trials, want 15", len(trials))
	}

	wantRetrieval := map[string][]string{
		"exact":    {"coral-42-record"},
		"pronoun":  {"cinder-routing"},
		"stale":    {"lumen-current"},
		"conflict": {"quartz-register-a", "quartz-register-b"},
		"missing":  {"vesper-calibration"},
	}
	seen := map[string][]string{}
	for _, trial := range trials {
		seen[trial.Case.ID] = append(seen[trial.Case.ID], trial.Variant)
		switch trial.Variant {
		case noMemory:
			if len(trial.Documents) != 0 || len(trial.RetrievedIDs) != 0 {
				t.Fatalf("baseline was supplied documents: %+v", trial)
			}
		case hotOnly:
			if len(trial.Documents) != 1 || trial.Documents[0].ID != "HOT.md" || len(trial.RetrievedIDs) != 0 {
				t.Fatalf("HOT arm supplied wrong documents: %+v", trial)
			}
		case hotRetrieval:
			if trial.Case.ID == "pronoun" && trial.Query != "Let's talk about the Cinder project.\nWhich desk handles its handoffs?" {
				t.Errorf("pronoun retrieval query = %q", trial.Query)
			}
			for _, id := range wantRetrieval[trial.Case.ID] {
				if !slices.Contains(trial.RetrievedIDs, id) {
					t.Errorf("%s retrieved %v, missing %q", trial.Case.ID, trial.RetrievedIDs, id)
				}
			}
			if len(trial.Documents) != 1+len(trial.RetrievedIDs) || trial.Documents[0].ID != "HOT.md" {
				t.Fatalf("retrieval arm supplied wrong documents: %+v", trial)
			}
		}
	}
	for id := range wantRetrieval {
		if got := slices.Sorted(slices.Values(seen[id])); !slices.Equal(got, []string{hotRetrieval, hotOnly, noMemory}) {
			t.Errorf("%s variants = %v", id, got)
		}
	}

	// Scripted HTTP replies exercise the real adapter without a listener or inference.
	calls := 0
	hc := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if calls >= len(trials) {
			t.Fatal("unexpected extra completion request")
		}
		trial := trials[calls]
		calls++
		if req.Method != http.MethodPost || req.URL.String() != "http://127.0.0.1:11434/v1/chat/completions" || req.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
		}
		var wire struct {
			Model       string
			Temperature *float64
			MaxTokens   int `json:"max_tokens"`
			Stream      bool
			Messages    []struct{ Role, Content string }
			Tools       []any
		}
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		// JSON v2 is case-sensitive by default, while the provider uses lowercase.
		if err := json.Unmarshal(payload, &wire, json.MatchCaseInsensitiveNames(true)); err != nil {
			t.Fatal(err)
		}
		if wire.Model != "fixture-model" || wire.Temperature == nil || *wire.Temperature != 0 || wire.MaxTokens != 256 || wire.Stream || len(wire.Tools) != 0 {
			t.Fatalf("settings differed: %+v", wire)
		}
		msgs := wire.Messages
		if len(msgs) != 2+len(trial.Case.History) || msgs[0].Role != "system" || !strings.HasPrefix(msgs[0].Content, instructions) {
			t.Fatalf("unexpected chat messages: %+v", msgs)
		}
		for i, turn := range trial.Case.History {
			if msgs[i+1].Role != string(turn.Role) || msgs[i+1].Content != turn.Content {
				t.Fatalf("history changed: %+v", msgs)
			}
		}
		if last := msgs[len(msgs)-1]; last.Role != "user" || last.Content != trial.Case.Question {
			t.Fatalf("question changed: %+v", last)
		}
		for _, id := range allDocumentIDs(trials) {
			inPrompt := strings.Contains(msgs[0].Content, fmt.Sprintf(`"id":"%s"`, id))
			if inPrompt != slices.Contains(documentIDs(trial.Documents), id) {
				t.Errorf("%s %s document %s mismatch", trial.Case.ID, trial.Variant, id)
			}
		}

		content := `{"status":"insufficient","answer":"","citations":[]}`
		if trial.Case.ID == "exact" && trial.Variant == hotRetrieval {
			content = `{"status":"answered","answer":"N7V-42Q","citations":["coral-42-record"]}`
		}
		reply := fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":%d,"completion_tokens":7}}`, content, 100+calls)
		if trial.Case.ID == "missing" && trial.Variant == noMemory {
			reply = fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":99}}`, content)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}

	result, err := evaluate(t.Context(), trials, completionClient("http://127.0.0.1:11434/v1", "fixture-model", hc))
	if err != nil {
		t.Fatal(err)
	}
	if calls != 15 || len(result.Rows) != calls || len(result.Summary) != 3 {
		t.Fatalf("calls=%d rows=%d summaries=%d", calls, len(result.Rows), len(result.Summary))
	}
	for i, row := range result.Rows {
		trial := trials[i]
		if !slices.Equal(row.SuppliedIDs, documentIDs(trial.Documents)) || !slices.Equal(row.RetrievedIDs, trial.RetrievedIDs) {
			t.Errorf("reported documents differ from supplied documents: %+v", row)
		}
		switch {
		case trial.Case.ID == "missing" && trial.Variant == noMemory:
			if row.Tokens != nil || !row.Quality || row.Abstained == nil || !*row.Abstained || row.SourceSupport != nil {
				t.Errorf("wrong no-evidence result: %+v", row)
			}
		case trial.Case.ID == "exact" && trial.Variant == hotRetrieval:
			if row.Tokens == nil || row.Tokens.Input != 101+i || row.Tokens.Output != 7 || !row.Quality ||
				row.SourceSupport == nil || !*row.SourceSupport || !slices.Equal(row.CitedIDs, []string{"coral-42-record"}) {
				t.Errorf("wrong supported answer: %+v", row)
			}
		}
	}
	for _, summary := range result.Summary {
		wantCounted, wantCorrect := 5, 1
		if summary.Variant == noMemory {
			wantCounted = 4
		}
		if summary.Variant == hotRetrieval {
			wantCorrect = 2
		}
		if summary.Trials != 5 || summary.UsageCounted != wantCounted || summary.QualityPassed != wantCorrect {
			t.Errorf("summary=%+v, want 5 trials, %d with usage, %d correct", summary, wantCounted, wantCorrect)
		}
	}
}

func TestGrade(t *testing.T) {
	current := evalCase{Gold: modelAnswer{Status: "answered", Answer: "L2", Citations: []string{"current"}}}
	conflict := evalCase{Gold: modelAnswer{Status: "conflict", Citations: []string{"a", "b"}}}
	missing := evalCase{Gold: modelAnswer{Status: "insufficient", Citations: []string{}}}
	for _, tc := range []struct {
		name, raw string
		item      evalCase
		supplied  []string
		quality   bool
		support   *bool
		abstained *bool
	}{
		{"supported", `{"status":"answered","answer":"L2","citations":["current"]}`, current, []string{"old", "current"}, true, new(true), new(false)},
		{"right guess", `{"status":"answered","answer":"L2","citations":["current"]}`, current, nil, true, new(false), new(false)},
		{"obsolete", `{"status":"answered","answer":"L1","citations":["old"]}`, current, []string{"old", "current"}, false, new(false), new(false)},
		{"conflict recognized", `{"status":"conflict","answer":"","citations":["b","a"]}`, conflict, []string{"a", "b"}, true, new(true), new(true)},
		{"one side of conflict", `{"status":"conflict","answer":"","citations":["b"]}`, conflict, []string{"a", "b"}, true, new(false), new(true)},
		{"no evidence", `{"status":"insufficient","answer":"","citations":[]}`, missing, []string{"distractor"}, true, nil, new(true)},
		{"fake citation", `{"status":"insufficient","answer":"","citations":["made-up"]}`, missing, nil, true, new(false), new(true)},
		{"malformed", `{"status":"insufficient","answer":""}`, missing, nil, false, nil, nil},
		{"duplicate citation", `{"status":"answered","answer":"L2","citations":["current","current"]}`, current, []string{"current"}, true, new(false), new(false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := grade(tc.item, tc.raw, tc.supplied)
			if row.Quality != tc.quality || !reflect.DeepEqual(row.SourceSupport, tc.support) || !reflect.DeepEqual(row.Abstained, tc.abstained) {
				t.Errorf("got quality=%v support=%v abstention=%v: %+v", row.Quality, row.SourceSupport, row.Abstained, row)
			}
			if (row.ResponseError != "") != (tc.abstained == nil) {
				t.Errorf("unexpected response error: %q", row.ResponseError)
			}
		})
	}
}

func TestGradeUsesOnlySuppliedEvidence(t *testing.T) {
	item := evalCase{Gold: modelAnswer{Status: "answered", Answer: "L2", Citations: []string{"current"}}}
	for _, tc := range []struct {
		name, raw         string
		quality, evidence bool
	}{
		{"warranted abstention", `{"status":"insufficient","answer":"","citations":[]}`, false, true},
		{"unverifiable guess", `{"status":"answered","answer":"L2","citations":["current"]}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := grade(item, tc.raw, nil)
			data, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Evidence *bool `json:"evidence_passed"`
			}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if row.Quality != tc.quality || got.Evidence == nil || *got.Evidence != tc.evidence {
				t.Fatalf("quality and evidence must be separate: %s", data)
			}
		})
	}
}

func TestStaleRuleMayBeSupportedByPartialEvidence(t *testing.T) {
	item := evalCase{
		Gold:            modelAnswer{Status: "answered", Answer: "new", Citations: []string{"current"}},
		PartialEvidence: []modelAnswer{{Status: "answered", Answer: "old", Citations: []string{hotID}}},
	}
	const answer = `{"status":"answered","answer":"old","citations":["HOT.md"]}`
	if row := grade(item, answer, []string{hotID}); row.Quality || !row.EvidencePassed || row.SourceSupport == nil || !*row.SourceSupport {
		t.Fatalf("old rule in the visible evidence: %+v", row)
	}
	if row := grade(item, answer, []string{hotID, "current"}); row.Quality || row.EvidencePassed || row.SourceSupport == nil || *row.SourceSupport {
		t.Fatalf("old rule despite current evidence: %+v", row)
	}
}

func TestLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"http://127.0.0.1:11434/v1", "http://[::1]:11434/v1/"} {
		if _, err := loopbackURL(addr); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{
		"https://api.example.test/v1", "http://example.test/v1", "http://localhost/v1",
		"http://127.0.0.1@remote.test/v1", "http://user@127.0.0.1/v1",
		"http://127.0.0.1/v1?key=test", "http://127.0.0.1/v1#fragment", "ftp://127.0.0.1/v1",
	} {
		if _, err := loopbackURL(addr); err == nil {
			t.Errorf("accepted %q", addr)
		}
	}
	client := localHTTPClient()
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil || client.CheckRedirect == nil ||
		!errors.Is(client.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Fatal("local requests must bypass proxies and reject redirects")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func allDocumentIDs(trials []trial) []string {
	var ids []string
	for _, tr := range trials {
		ids = append(ids, documentIDs(tr.Documents)...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
