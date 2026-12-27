package llm_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/adapter/usagejsonl"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

// Exercise the real client, meter and journal with a synthetic HTTP exchange.
func recorded(t *testing.T, stream bool, body string, failed bool) domain.ModelCall {
	t.Helper()
	return recordedStatus(t, stream, body, http.StatusOK, failed)
}

func recordedStatus(t *testing.T, stream bool, body string, status int, failed bool) domain.ModelCall {
	t.Helper()
	requests := 0
	srv := stubServer(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	j := usagejsonl.Journal{Path: filepath.Join(t.TempDir(), "calls.jsonl")}
	client := llm.Client{BaseURL: srv.URL + "/private-url", Model: "acme/request:v1", Key: key, HTTP: srv.Client()}
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	m := usage.NewMeter(client, "configured", usage.AnswerOrSearch, j, clock, func(err error) { t.Fatal(err) }, usage.WithChat("chat-id"), usage.WithRoute(domain.GatewayRoute))
	msgs := []chat.ModelMessage{{Role: chat.RoleUser, Content: "private-prompt"}}
	var err error
	if stream {
		_, err = m.(chat.Streamer).Stream(t.Context(), msgs, nil, func(string) {})
	} else {
		_, err = m.Complete(t.Context(), msgs, nil)
	}
	if (err != nil) != failed {
		t.Fatalf("failed=%t, err=%v", failed, err)
	}
	if requests != 1 {
		t.Fatalf("expected one request, got %d", requests)
	}
	raw, err := os.ReadFile(j.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "\n") != 1 {
		t.Fatalf("expected one line: %s", raw)
	}
	for _, secret := range []string{"private-prompt", "private-answer", "private-url", "http://", "https://", "Authorization", "Bearer", key, "sk-private", "private-header"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("journal leaked %q: %s", secret, raw)
		}
	}
	calls, bad, err := j.Load()
	if err != nil || bad != 0 || len(calls) != 1 {
		t.Fatalf("load: %v, %d, %s", err, bad, raw)
	}
	c := calls[0]
	if c.Failed() != failed || c.Chat() != "chat-id" || c.Model() != "configured" || c.Route() != domain.GatewayRoute || c.Details().RequestModel != "acme/request:v1" {
		t.Fatalf("call: %+v", c)
	}
	return c
}

func TestTextUsageJournal(t *testing.T) {
	const totals = `"prompt_tokens":510,"completion_tokens":42,"prompt_tokens_details":{"cached_tokens":30,"cache_write_tokens":0},"completion_tokens_details":{"reasoning_tokens":7}`
	const identity = `"model":"acme/response-2","provider":"actual","headers":{"private-header":"sk-private"}`
	const final = `data: {"choices":[],"usage":{` + totals + `,"cost":0.00021497}}` + "\n\n"
	const delta = `data: {"choices":[{"delta":{"content":"private-answer"},"finish_reason":"stop"}],` + identity + `}` + "\n\n"
	for _, tt := range []struct {
		name, body string
		stream     bool
		took       time.Duration
	}{
		{"ordinary", `{"choices":[{"message":{"content":"private-answer"}}],` + identity + `,"usage":{` + totals + `},"providerMetadata":{"gateway":{"cost":"0.00021497","url":"https://private-url"}}}`, false, time.Second},
		{"repeated SSE snapshot", delta + final + final + "data: [DONE]\n\n", true, 2 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := recorded(t, tt.stream, tt.body, false)
			if !c.Counted() || c.In() != 510 || c.Out() != 42 || !c.Billed() || c.Cost() != 214_970_000 || c.FirstToken() != time.Second || c.Took() != tt.took {
				t.Fatalf("lost price, totals or timing: %+v", c)
			}
			d := c.Details()
			if d.ResponseModel != "acme/response-2" || d.Provider != "actual" || d.Reasoning == nil || *d.Reasoning != 7 || d.CacheRead == nil || *d.CacheRead != 30 || d.CacheWrite == nil || *d.CacheWrite != 0 {
				t.Fatalf("details: %+v", d)
			}
		})
	}
}

func TestTextUsageUnknownAndZero(t *testing.T) {
	const start = `{"choices":[{"message":{"content":"private-answer"}}],"usage":`
	for _, tt := range []struct {
		name, usage              string
		counted, billed, invalid bool
	}{
		{"missing", "null", false, false, false},
		{"zero", `{"cost":"0","prompt_tokens":0,"completion_tokens":0}`, true, true, false},
		{"partial", `{"prompt_tokens":1,"cost":0}`, false, true, false},
		{"negative", `{"cost":-1,"prompt_tokens":-1,"completion_tokens":0}`, false, false, true},
		{"overflow", `{"cost":"9223372036854775808","prompt_tokens":9223372036854775808,"completion_tokens":1}`, false, false, true},
		{"invalid", `{"cost":true,"prompt_tokens":"bad","completion_tokens":0}`, false, false, true},
		{"precision", `{"cost":"0.0000000000001","prompt_tokens":0,"completion_tokens":0}`, true, false, true},
		{"bad detail", `{"cost":null,"completion_tokens_details":{"reasoning_tokens":-1},"prompt_tokens_details":{"cached_tokens":9223372036854775808}}`, false, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := recorded(t, false, start+tt.usage+`,"model":"https://private-url","provider":"sk-private","providerMetadata":{"gateway":{"routing":{"finalProvider":"Authorization: Bearer private-header"}}}}`, false)
			if c.Counted() != tt.counted || c.Billed() != tt.billed || c.Cost() != 0 || c.Details() != (domain.CallDetails{RequestModel: "acme/request:v1", CostInvalid: tt.invalid}) {
				t.Fatalf("unexpected facts: %+v", c)
			}
		})
	}
}

func TestTextUsageFailure(t *testing.T) {
	const price = `{"choices":[],"usage":{"cost":"0.00021497"}}`
	for _, tt := range []struct {
		name, body     string
		stream, billed bool
	}{
		{"no choices", price, false, true},
		{"empty tool", `{"choices":[{"message":{"tool_calls":[{}]}}],"usage":{"cost":"0.00021497"}}`, false, true},
		{"empty message", `{"choices":[{"message":{"content":" "}}],"usage":{"cost":0.00021497}}`, false, true},
		{"wrong message shape", `{"choices":[{"message":{"content":[]}}],"usage":{"cost":0.00021497}}`, false, true},
		{"no delta", "data: " + price + "\ndata: [DONE]\n", true, true},
		{"wrong delta shape", "data: " + `{"choices":[{"delta":{"content":[]}}],"usage":{"cost":0.00021497}}`, true, true},
		{"break before usage", `data: {"choices":[{"delta":{"content":"private-answer"}}]}`, true, false},
		{"break with reflected answer", `data: {"choices":[{"delta":{"content":"private-answer"}}],"model":"private-answer"}`, true, false},
		{"error after usage", "data: " + price + "\ndata: " + `{"error":{"message":"private-answer"}}`, true, true},
		{"error, reflected text and usage together", `data: {"choices":[{"delta":{"content":"private-answer"}}],"model":"private-answer","provider":"private-answer","error":{"message":"failed"},"usage":{"cost":0.00021497}}`, true, true},
		{"error after a fragmented reflected answer", `data: {"choices":[{"delta":{"content":"private-"}}]}` + "\n\n" + `data: {"choices":[{"delta":{"content":"answer"}}],"model":"private-answer","provider":"private-answer","error":{"message":"failed"},"usage":{"cost":0.00021497}}`, true, true},
		{"reflected error", `{"error":{"message":"private-answer"},"model":"private-answer","provider":"private-answer","usage":{"cost":0.00021497}}`, false, true},
		{"reflected streaming error", `data: {"error":"private-answer","model":"private-answer","provider":"private-answer","usage":{"cost":0.00021497}}`, true, true},
		{"reflected streaming error object", `data: {"error":{"message":"private-answer"},"model":"private-answer","provider":"private-answer","usage":{"cost":0.00021497}}`, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := recorded(t, tt.stream, tt.body, true)
			if c.Counted() || c.Billed() != tt.billed || (tt.billed && c.Cost() != 214_970_000) {
				t.Fatalf("failed call: %+v", c)
			}
		})
	}
}

func TestTextUsageDoesNotRecordReflectedCredentialsOrPrompts(t *testing.T) {
	for _, stream := range []bool{false, true} {
		body := `{"choices":[{"message":{"content":"private-answer"}}],"model":"private-prompt","provider":"` + key + `"}`
		if stream {
			body = "data: " + `{"choices":[{"delta":{"content":"private-answer"}}],"model":"private-prompt","provider":"` + key + `"}` + "\ndata: [DONE]\n"
		}
		if d := recorded(t, stream, body, false).Details(); d.Provider != "" || d.ResponseModel != "" {
			t.Fatalf("reflected data: %+v", d)
		}
	}
}

func TestTextUsageBilledHTTPErrorDoesNotRetry(t *testing.T) {
	const errorBody = `{"choices":[{"message":{"content":"private-answer"}}],"model":"private-answer","usage":{"cost":0.00021497,"prompt_tokens":10,"completion_tokens":0}}`
	for _, stream := range []bool{false, true} {
		c := recordedStatus(t, stream, errorBody, http.StatusBadRequest, true)
		if !c.Billed() || c.Cost() != 214_970_000 || !c.Counted() || c.In() != 10 || c.Out() != 0 {
			t.Fatalf("billing not preserved: %+v", c)
		}
	}
}

func TestTextUsageCountersAlonePermitStreamOptionsFallback(t *testing.T) {
	requests := 0
	srv := stubServer(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		if requests == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"usage":{"prompt_tokens":10,"completion_tokens":0}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\ndata: [DONE]\n")
	})
	c := llm.Client{BaseURL: srv.URL, Model: "vendor/demo", HTTP: srv.Client()}
	reply, err := c.Stream(t.Context(), nil, nil, func(string) {})
	if err != nil || reply.Content != "ok" || requests != 2 {
		t.Fatalf("stream options fallback: %d requests, reply %+v, error %v", requests, reply, err)
	}
}

func TestTextUsageGateway(t *testing.T) {
	c := recorded(t, true, `data: {"choices":[{"delta":{"content":"private-answer"}}],"usage":{"cache_read_input_tokens":3,"cache_creation_input_tokens":5,"prompt_tokens":9,"completion_tokens":1}}
data: {"providerMetadata":{"gateway":{"cost":0.00021497,"routing":{"finalProvider":"actual"}}}}
data: {"provider":"relay","usage":{"cost":0}}
data: [DONE]
`, false)
	d := c.Details()
	if !c.Billed() || c.Cost() != 214_970_000 || !c.Counted() || c.In() != 9 || c.Out() != 1 || d.Provider != "actual" || d.ResponseModel != "" || d.CacheRead == nil || *d.CacheRead != 3 || d.CacheWrite == nil || *d.CacheWrite != 5 {
		t.Fatalf("split metadata: %+v", c)
	}
}

func TestTextUsageChatCompletionsProviderMetadata(t *testing.T) {
	const meta = `"provider_metadata":{"gateway":{"cost":"0.0002","gatewayCost":"0.00021497","routing":{"finalProvider":"actual","resolvedProvider":"preferred"}}}`
	const totals = `"usage":{"prompt_tokens":10,"completion_tokens":5,"cost":2e-4}`
	for _, tt := range []struct {
		name, body string
		stream     bool
	}{
		{"message", `{"choices":[{"message":{"content":"private-answer",` + meta + `}}],"provider":"relay",` + totals + `}`, false},
		{"final delta", "data: " + `{"choices":[{"delta":{"content":"private-answer"}}],"provider":"relay"}` + "\n" +
			"data: " + `{"choices":[{"delta":{` + meta + `},"finish_reason":"stop"}]}` + "\n" +
			"data: " + `{"choices":[],` + totals + `,"provider":"relay"}` + "\ndata: [DONE]\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := recorded(t, tt.stream, tt.body, false)
			if c.Cost() != 214_970_000 || !c.Counted() || c.In() != 10 || c.Out() != 5 || c.Details().Provider != "actual" || c.Details().CostInvalid {
				t.Fatalf("accounting: %+v", c)
			}
		})
	}
	c := recorded(t, false, `{"choices":[{"message":{"content":"private-answer","provider_metadata":{"gateway":{"routing":{"resolvedProvider":"preferred"}}}}}],"usage":{"cost":2.1497e-4}}`, false)
	if c.Cost() != 214_970_000 || !c.Billed() || c.Details().Provider != "" {
		t.Fatalf("scientific price or preferred route: %+v", c)
	}
}
