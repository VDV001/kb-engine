// Command memory-eval compares synthetic memory QA with a local completion server.
package main

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/adapter/memorydir"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/daniil/kb-engine/internal/usecase/memory"
)

const (
	noMemory     = "no_memory"
	hotOnly      = "hot_only"
	hotRetrieval = "hot_and_retrieval"

	hotID       = "HOT.md"
	temperature = 0.0
	maxTokens   = 256
)

const instructions = `Answer the latest user question using only the supplied documents as evidence. Prior turns clarify references. HOT notes can be superseded by newer approved documents. If supplied sources of equal authority disagree and neither supersedes the other, report a conflict. If the sources do not establish the answer, report insufficient evidence.

Return exactly one JSON object with three fields:
- "status": "answered", "conflict", or "insufficient".
- "answer": for "answered", the exact requested code, desk ID, or marker alone. Otherwise "".
- "citations": a JSON array of the IDs of documents that establish the answer, or both sides of the conflict. For insufficient evidence use [].`

//go:embed dataset.json
var datasetJSON []byte

var variants = [...]string{noMemory, hotOnly, hotRetrieval}

type dataset struct {
	Hot   string     `json:"hot"`
	Cold  []document `json:"cold"`
	Cases []evalCase `json:"cases"`
}

type document struct {
	ID          string `json:"id"`
	Topic       string `json:"topic,omitempty"`
	Description string `json:"description,omitempty"`
	Text        string `json:"text"`
}

type historyTurn struct {
	Role    chat.Role `json:"role"`
	Content string    `json:"content"`
}

type evalCase struct {
	ID              string        `json:"id"`
	Question        string        `json:"question"`
	History         []historyTurn `json:"history,omitempty"`
	Gold            modelAnswer   `json:"gold"`
	PartialEvidence []modelAnswer `json:"partial_evidence,omitempty"`
}

type trial struct {
	Case         evalCase   `json:"case"`
	Variant      string     `json:"variant"`
	Query        string     `json:"retrieval_query,omitempty"`
	RetrievedIDs []string   `json:"retrieved_ids"`
	Documents    []document `json:"supplied_documents"`
}

func prepare(dir string) ([]trial, error) {
	var data dataset
	if err := json.Unmarshal(datasetJSON, &data); err != nil {
		return nil, fmt.Errorf("decode synthetic dataset: %w", err)
	}
	store := memorydir.New(dir)
	svc := memory.New(store, memory.Limits{})
	if err := seedMemory(store, svc, data); err != nil {
		return nil, err
	}
	snapshot, err := store.Load()
	if err != nil {
		return nil, err
	}
	cold, err := coldDocuments(store)
	if err != nil {
		return nil, err
	}
	return planTrials(svc, data.Cases, document{ID: hotID, Text: snapshot.Hot}, cold)
}

func seedMemory(store *memorydir.Store, svc *memory.Service, data dataset) error {
	if err := svc.Init(); err != nil {
		return err
	}
	for _, doc := range data.Cold {
		if _, err := svc.Add(doc.ID, doc.Topic, doc.Description, doc.Text); err != nil {
			return fmt.Errorf("add %s: %w", doc.ID, err)
		}
	}
	return store.SaveHot(data.Hot)
}

func coldDocuments(store *memorydir.Store) (map[string]document, error) {
	indexed, err := store.ColdTexts()
	if err != nil {
		return nil, err
	}
	cold := make(map[string]document, len(indexed))
	for _, record := range indexed {
		note := record.Note
		cold[note.Name] = document{ID: note.Name, Topic: note.Topic, Description: note.Description, Text: record.Body}
	}
	return cold, nil
}

func planTrials(svc *memory.Service, cases []evalCase, hot document, cold map[string]document) ([]trial, error) {
	trials := make([]trial, 0, len(cases)*len(variants))
	for i, item := range cases {
		query := retrievalQuery(item)
		result, err := svc.Find(query, memory.FindOptions{Mode: memory.ModeText, Limit: memory.DefaultFindLimit})
		if err != nil {
			return nil, fmt.Errorf("retrieve for %s: %w", item.ID, err)
		}
		// Rotate request position across cases while keeping the same question and history.
		for j := range variants {
			row := trial{Case: item, Variant: variants[(i+j)%len(variants)], Documents: []document{}, RetrievedIDs: []string{}}
			if row.Variant != noMemory {
				row.Documents = append(row.Documents, hot)
			}
			if row.Variant == hotRetrieval {
				row.Query = query
				for _, hit := range result.Hits {
					row.RetrievedIDs = append(row.RetrievedIDs, hit.Note.Name)
					row.Documents = append(row.Documents, cold[hit.Note.Name])
				}
			}
			trials = append(trials, row)
		}
	}
	return trials, nil
}

func retrievalQuery(item evalCase) string {
	var parts []string
	for _, turn := range item.History {
		if turn.Role == chat.RoleUser {
			parts = append(parts, turn.Content)
		}
	}
	return strings.Join(append(parts, item.Question), "\n")
}

func documentIDs(docs []document) []string {
	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.ID)
	}
	return ids
}

func (tr trial) messages() ([]chat.ModelMessage, error) {
	docs, err := json.Marshal(tr.Documents)
	if err != nil {
		return nil, err
	}
	msgs := []chat.ModelMessage{{Role: chat.RoleSystem, Content: instructions + "\n\nSupplied documents:\n" + string(docs)}}
	for _, turn := range tr.Case.History {
		msgs = append(msgs, chat.ModelMessage{Role: turn.Role, Content: turn.Content})
	}
	return append(msgs, chat.ModelMessage{Role: chat.RoleUser, Content: tr.Case.Question}), nil
}

func loopbackURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !net.ParseIP(u.Hostname()).IsLoopback() ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return "", errors.New("endpoint must be an HTTP(S) URL with a numeric loopback IP and without credentials, query or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func localHTTPClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Minute,
	}
}

func completionClient(endpoint, model string, hc *http.Client) llm.Client {
	return llm.Client{BaseURL: endpoint, Model: model, HTTP: hc, Temperature: new(temperature), MaxTokens: maxTokens}
}

func run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("memory-eval", flag.ContinueOnError)
	planOnly := fs.Bool("plan", false, "print the paired inputs and real retrieval results without contacting a model")
	endpoint := fs.String("endpoint", "http://127.0.0.1:11434/v1", "numeric loopback base URL of a local OpenAI-compatible server")
	model := fs.String("model", "", "exact installed model ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (!*planOnly && strings.TrimSpace(*model) == "") {
		return errors.New("pass -model with the installed model ID, or -plan for retrieval only")
	}
	base, err := loopbackURL(*endpoint)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "kb-memory-eval-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	trials, err := prepare(dir)
	if err != nil {
		return err
	}

	var output any = trialPlan{provenance: describeRun("retrieval_plan"), Trials: trials}
	if !*planOnly {
		client := completionClient(base, *model, localHTTPClient())
		defer client.HTTP.CloseIdleConnections()
		report, err := evaluate(context.Background(), trials, client)
		if err != nil {
			return err
		}
		output = report
	}
	if err := json.MarshalWrite(out, output, jsontext.WithIndent("  ")); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out)
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func sameIDs(got, want []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want)))
}

func validAnswer(a modelAnswer) bool {
	switch a.Status {
	case "answered":
		return strings.TrimSpace(a.Answer) != ""
	case "insufficient", "conflict":
		return a.Answer == ""
	default:
		return false
	}
}
