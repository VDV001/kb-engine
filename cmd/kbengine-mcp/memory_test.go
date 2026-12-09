package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/adapter/memorydir"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/memory"
	"github.com/daniil/kb-engine/internal/usecase/search"
)

func TestMemoryFindStatus823(t *testing.T) {
	const privateError = "synthetic upstream failure with private connection detail"
	for _, tt := range []struct {
		name, model, embedding, query string
		wantVia, wantReason           string
		wantName                      string
		wantMissing, wantStale        int
		wantStaleHit                  bool
	}{
		{name: "no index", query: "бюджет", wantVia: "text", wantReason: "no_index", wantName: "budget"},
		{name: "model mismatch", model: "another-model", query: "бюджет", wantVia: "text", wantReason: "model_mismatch", wantName: "budget"},
		{name: "dimension mismatch", model: memorydir.EmbedModel, embedding: "[1,0,0]", query: "бюджет", wantVia: "text", wantReason: "model_mismatch", wantName: "budget"},
		{name: "embedder failure", model: memorydir.EmbedModel, query: "бюджет", wantVia: "text", wantReason: "embedder_failure", wantName: "budget"},
		{name: "below threshold", model: memorydir.EmbedModel, embedding: "[0,1]", query: "бюджет", wantVia: "text", wantReason: "threshold", wantName: "budget", wantMissing: 1},
		{name: "empty after fallback", model: memorydir.EmbedModel, embedding: "[0,1]", query: "галактика", wantVia: "text", wantReason: "threshold", wantMissing: 1},
		{name: "fresh vector", model: memorydir.EmbedModel, embedding: "[1,0]", query: "галактика", wantVia: "vector", wantName: "budget", wantMissing: 1},
		{name: "stale digest", model: memorydir.EmbedModel, embedding: "[1,0]", query: "галактика", wantVia: "vector", wantName: "budget", wantMissing: 1, wantStale: 1, wantStaleHit: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			st := memorydir.New(dir)
			if err := st.Init(); err != nil {
				t.Fatal(err)
			}
			svc := memory.New(st, memory.Limits{})
			if _, err := svc.Add("budget", "финансы", "бюджет", "актуальный текст"); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Add("doctor", "здоровье", "врач", "без вектора"); err != nil {
				t.Fatal(err)
			}
			if tt.model != "" {
				notes, err := st.Load()
				if err != nil {
					t.Fatal(err)
				}
				digest := notes.Notes[0].Digest // budget, перед doctor
				if tt.wantStaleHit {
					digest = "previous-digest"
				}
				err = st.SaveVectors(memory.VectorIndex{Model: tt.model, Dims: 2, Entries: map[string]memory.VectorEntry{
					"budget": {Digest: digest, Vector: search.Vector{1, 0}},
				}})
				if err != nil {
					t.Fatal(err)
				}
			}

			// Подменяем только исходящий HTTP-запрос к Ollama. MCP, адаптер и файлы настоящие.
			previous := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = previous })
			http.DefaultTransport = memoryEmbedTransport(func(*http.Request) (*http.Response, error) {
				if tt.embedding == "" {
					return nil, errors.New(privateError)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
					`{"embedding":` + tt.embedding + `}`,
				))}, nil
			})
			ctx := t.Context()
			server := mcpserver.New(nil, search.Matcher{}, mcpserver.Config{Version: "test", Memory: memoryAgent{dir: dir}})
			ct, stp := mcp.NewInMemoryTransports()
			if _, err := server.Connect(ctx, stp, nil); err != nil {
				t.Fatal(err)
			}
			client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Close() })
			res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "memory_find", Arguments: map[string]any{"query": tt.query}})
			if err != nil || res.IsError || len(res.Content) == 0 {
				t.Fatalf("memory_find = %+v, %v", res, err)
			}
			raw := res.Content[0].(*mcp.TextContent).Text
			if strings.Contains(raw, privateError) || strings.Contains(raw, memorydir.EmbedURL) {
				t.Fatalf("memory_find exposed embedder details: %s", raw)
			}
			var reply struct {
				Via    string `json:"via"`
				Found  int    `json:"found"`
				Status *struct {
					Empty          bool   `json:"empty"`
					FallbackReason string `json:"fallback_reason"`
					MissingVectors int    `json:"missing_vectors"`
					StaleVectors   int    `json:"stale_vectors"`
				} `json:"status"`
				Notes []struct {
					Name        string `json:"name"`
					StaleVector bool   `json:"stale_vector"`
				} `json:"notes"`
			}
			if err := json.Unmarshal([]byte(raw), &reply); err != nil {
				t.Fatal(err)
			}
			if reply.Status == nil || reply.Status.Empty != (tt.wantName == "") ||
				reply.Status.FallbackReason != tt.wantReason || reply.Status.MissingVectors != tt.wantMissing ||
				reply.Status.StaleVectors != tt.wantStale {
				t.Errorf("unexpected search status in %s", raw)
			}
			if reply.Via != tt.wantVia || reply.Notes == nil || reply.Found != len(reply.Notes) ||
				(tt.wantName == "" && len(reply.Notes) != 0) ||
				(tt.wantName != "" && (len(reply.Notes) != 1 || reply.Notes[0].Name != tt.wantName || reply.Notes[0].StaleVector != tt.wantStaleHit)) {
				t.Errorf("unexpected hits in %s", raw)
			}
		})
	}
}

type memoryEmbedTransport func(*http.Request) (*http.Response, error)

func (f memoryEmbedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	_ = r.Body.Close()
	return f(r)
}

// Агент через MCP может найти и предложить, и только это: предложение уходит в
// очередь pending/, холодный и горячий слои не меняются.
func TestMemoryAgent_proposeGoesToTheQueueOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dvk-memory")
	st := memorydir.New(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	svc := memory.New(st, memory.Limits{})
	if _, err := svc.Add("pricing", "цены", "цену называть от нижней границы", "тело"); err != nil {
		t.Fatal(err)
	}
	agent := memoryAgent{dir: dir}

	if err := agent.Propose("new-rule", "git", "не пушить в main", "почему"); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.Pending(); len(left) != 1 || left[0].Note.Origin != domain.OriginAgent {
		t.Fatalf("pending = %+v", left)
	}
	snap, _ := st.Load()
	if len(snap.Notes) != 1 {
		t.Errorf("холодный слой тронут: %+v", snap.Notes)
	}
	if err := agent.Propose("Bad Name", "git", "x", ""); !errors.Is(err, domain.ErrInvalidNote) {
		t.Errorf("негодное имя: %v", err)
	}

	res, err := agent.Find("цену", 5)
	if err != nil || res.Via != "text" || len(res.Hits) != 1 || res.Hits[0].Name != "pricing" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestMemoryAgent_noMemoryYetIsAnError(t *testing.T) {
	agent := memoryAgent{dir: filepath.Join(t.TempDir(), "нет")}
	if err := agent.Propose("a", "t", "d", ""); err == nil {
		t.Error("памяти еще нет: предложение некуда класть")
	}
}

// Режим доверия агента идет из того же здоровья, что видит окно: свежая память —
// «ok», правка HOT.md мимо системы — «bad», устаревшие правила называются.
func TestMemoryAgent_trustFollowsTheHealth(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dvk-memory")
	st := memorydir.New(dir)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	agent := memoryAgent{dir: dir}
	if tr, err := agent.Trust(); err != nil || tr.Mode != "ok" {
		t.Fatalf("свежая память: %+v %v", tr, err)
	}
	hot := "# HOT\n\n" + domain.RulesHeading + "\n\n- Правило без отметки\n"
	if err := os.WriteFile(filepath.Join(dir, "HOT.md"), []byte(hot), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := agent.Trust()
	if err != nil || tr.Mode != "bad" || len(tr.StaleRules) != 1 || tr.StaleRules[0] != "Правило без отметки" {
		t.Fatalf("правка мимо системы: %+v %v", tr, err)
	}
	if _, err := (memoryAgent{dir: filepath.Join(t.TempDir(), "нет")}).Trust(); err == nil {
		t.Error("памяти нет: режим не определить")
	}
}

// Завал в очереди доходит до агента: при QueueHardCap предложениях Trust называет очередь полной, на одно меньше — нет.
func TestMemoryAgent_trustReportsAFullQueue(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dvk-memory")
	if err := memorydir.New(dir).Init(); err != nil {
		t.Fatal(err)
	}
	agent := memoryAgent{dir: dir}
	for i := range domain.QueueHardCap {
		if i == domain.QueueHardCap-1 {
			if tr, err := agent.Trust(); err != nil || tr.QueueFull {
				t.Fatalf("%d предложений: очередь еще не полна: %+v %v", i, tr, err)
			}
		}
		if err := agent.Propose(fmt.Sprintf("rule-%d", i), "git", "правило", ""); err != nil {
			t.Fatal(err)
		}
	}
	if tr, err := agent.Trust(); err != nil || !tr.QueueFull || tr.Mode != "ok" {
		t.Fatalf("%d предложений: очередь полна, режим не меняется: %+v %v", domain.QueueHardCap, tr, err)
	}
}
