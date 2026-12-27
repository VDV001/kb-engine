package llm_test

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

const gateway = "https://ai-gateway.vercel.sh/v1"

func TestProviderPolicyCheck(t *testing.T) {
	for _, p := range []llm.ProviderPolicy{{}, {Mode: "prefer", Provider: "a-1_b"}, {Mode: "strict", Provider: strings.Repeat("a", 79)}} {
		if err := p.Check(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, p := range []llm.ProviderPolicy{{Provider: "a"}, {Mode: "prefer"}, {Mode: "strict"}, {Mode: "auto", Provider: "a"}} {
		if !errors.Is(p.Check(), llm.ErrProviderRoute) {
			t.Errorf("accepted %+v", p)
		}
	}
	for _, slug := range []string{"A", "а", "a/b", "a.b", "a ", "a\n", "sk-private", strings.Repeat("a", 80)} {
		if !errors.Is((llm.ProviderPolicy{Mode: "strict", Provider: slug}).Check(), llm.ErrProviderRoute) {
			t.Errorf("accepted %q", slug)
		}
	}
}

func TestProviderWire(t *testing.T) {
	for _, tt := range []struct{ mode, base, requested, options, actual string }{
		{"", gateway, "", "", ""},
		{"", "http://localhost:11434/v1", "", "", ""},
		{"prefer", gateway, "chosen", `{"gateway":{"order":["chosen"]}}`, "other"},
		{"strict", gateway, "chosen", `{"gateway":{"only":["chosen"]}}`, "chosen"},
		{"strict", gateway, "chosen", `{"gateway":{"only":["chosen"]}}`, ""},
	} {
		t.Run(tt.mode+"/"+tt.base+"/"+tt.actual, func(t *testing.T) {
			calls := 0
			srv := stubServer(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]any
				if err := json.UnmarshalRead(r.Body, &body); err != nil {
					t.Fatal(err)
				}
				if r.URL.String() != tt.base+"/chat/completions" || body["model"] != "vendor/demo" {
					t.Fatalf("wrong endpoint or model: %v %v", r.URL, body)
				}
				if _, ok := body["models"]; ok {
					t.Fatal("unexpected model fallback")
				}
				options, present := body["providerOptions"]
				raw, err := json.Marshal(options)
				if err != nil || present != (tt.options != "") || (present && string(raw) != tt.options) {
					t.Fatalf("options %s, err %v", raw, err)
				}
				w.Header().Set("Content-Type", "application/json")
				if calls == 1 {
					_, _ = io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"id","function":{"name":"lookup","arguments":"{}"}}]}}]}`)
					return
				}
				messages, err := json.Marshal(body["messages"])
				if err != nil || !strings.Contains(string(messages), `"tool_call_id":"id"`) {
					t.Fatal("missing tool result")
				}
				provider := ""
				if tt.actual != "" {
					provider = `,"provider":"` + tt.actual + `"`
				}
				_, _ = io.WriteString(w, `{"model":"vendor/demo"`+provider+`,"requested_provider":"forged","choices":[{"message":{"content":"ok"}}]}`)
			})
			c := llm.Client{BaseURL: tt.base, Model: "vendor/demo", HTTP: srv.Client(), ProviderPolicy: llm.ProviderPolicy{Mode: tt.mode, Provider: tt.requested}}
			first, err := c.Complete(t.Context(), nil, nil)
			if err != nil || len(first.ToolCalls) != 1 || first.Usage.Details.RequestedProvider != tt.requested || first.Usage.Details.Provider != "" {
				t.Fatalf("first: %+v %v", first, err)
			}
			msgs := []chat.ModelMessage{{Role: "assistant", ToolCalls: first.ToolCalls}, {Role: "tool", ToolCallID: "id", Content: "result"}}
			reply, err := c.Stream(t.Context(), msgs, nil, func(string) {})
			d := reply.Usage.Details
			if err != nil || calls != 2 || reply.Content != "ok" || d.RequestedProvider != tt.requested || d.Provider != tt.actual {
				t.Fatalf("follow-up: %+v %v, calls %d", reply, err, calls)
			}
		})
	}
}

func TestProviderRejectsBeforeTransport(t *testing.T) {
	srv := stubServer(func(http.ResponseWriter, *http.Request) { t.Fatal("request escaped") })
	for _, mode := range []string{"prefer", "strict"} {
		for _, base := range []string{"", "http://localhost/v1", "http://ai-gateway.vercel.sh/v1", gateway + "?x", gateway + "#x", gateway + "/other", "https://ai-gateway.vercel.sh.evil/v1", "https://user@ai-gateway.vercel.sh/v1", "https://ai-gateway.vercel.sh:8443/v1", "https://ai-gateway.vercel.sh/%761", gateway} {
			c := llm.Client{BaseURL: base, Key: key, HTTP: srv.Client(), ProviderPolicy: llm.ProviderPolicy{Mode: mode, Provider: "chosen"}}
			if base == gateway {
				c.ProviderPolicy.Provider = "bad slug"
			}
			msgs := []chat.ModelMessage{{Content: "private"}}
			_, err := c.Complete(t.Context(), msgs, nil)
			_, streamErr := c.Stream(t.Context(), msgs, nil, func(string) {})
			for _, e := range []error{err, streamErr} {
				if !errors.Is(e, llm.ErrProviderRoute) || strings.Contains(e.Error(), key) || strings.Contains(e.Error(), "private") {
					t.Fatalf("%q: %v", base, e)
				}
			}
		}
	}
}

func TestProviderStrictSingleAttempt(t *testing.T) {
	for _, code := range []int{307, 308, 400, 429, 500, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			calls := 0
			srv := stubServer(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls > 1 {
					t.Fatal("replayed request")
				}
				body, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(body), `"stream_options":{"include_usage":true}`) {
					t.Fatal("missing usage request")
				}
				w.Header().Set("Location", "https://other.invalid/")
				w.WriteHeader(code)
				_, _ = io.WriteString(w, `{"error":{"message":"private"},"provider":"chosen","usage":{"prompt_tokens":5,"completion_tokens":0}}`)
			})
			c := llm.Client{HTTP: srv.Client(), BaseURL: gateway, Key: key, ProviderPolicy: llm.ProviderPolicy{Mode: "strict", Provider: "chosen"}}
			reply, err := c.Stream(t.Context(), nil, nil, func(string) {})
			if !errors.Is(err, llm.ErrServer) || !errors.Is(err, llm.ErrProviderRoute) || strings.Contains(err.Error(), "private") || calls != 1 || reply.Usage.In != 5 || reply.Usage.Details.RequestedProvider != "chosen" || reply.Usage.Details.Provider != "chosen" {
				t.Fatalf("calls %d, reply %+v, err %v", calls, reply, err)
			}
		})
	}
}

func TestStrictLateProviderMismatch(t *testing.T) {
	srv := stubServer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"partial"}}]}
data: {"choices":[{"delta":{"provider_metadata":{"gateway":{"routing":{"finalProvider":"other"}}}}}]}
data: {"choices":[{"delta":{"content":"discard"}}]}
data: {"usage":{"prompt_tokens":8,"completion_tokens":2,"cost":0.01}}
data: [DONE]
`)
	})
	c := llm.Client{BaseURL: gateway, HTTP: srv.Client(), Model: "vendor/demo", ProviderPolicy: llm.ProviderPolicy{Mode: "strict", Provider: "chosen"}}
	var shown string
	reply, err := c.Stream(t.Context(), nil, nil, func(s string) { shown = s })
	u := reply.Usage
	if !errors.Is(err, llm.ErrProviderRoute) || reply.Content != "" || shown != "" ||
		u.Details.Provider != "other" || u.Details.RequestedProvider != "chosen" || u.In != 8 || u.Out != 2 || u.CostPico == nil {
		t.Fatalf("late mismatch: %+v %q %v", reply, shown, err)
	}
}

func TestStrictChecksProviderBeforeAccountingMergeAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		name   string
		chunks string
	}{
		{"later top-level provider", `data: {"provider":"chosen","choices":[{"delta":{"content":"partial"}}]}
data: {"provider":"other","choices":[{"delta":{"content":"tail"}}]}
`},
		{"invalid provider is not missing", `data: {"provider":"chosen","choices":[{"delta":{"content":"partial"}}]}
data: {"provider":"other provider","choices":[{"delta":{"content":"tail"}}]}
`},
		{"conflicting final providers are not confirmed", `data: {"providerMetadata":{"gateway":{"routing":{"finalProvider":"alpha"}}},"choices":[{"delta":{"content":"partial"}}]}
data: {"providerMetadata":{"gateway":{"routing":{"finalProvider":"beta"}}}}
`},
		{"provider equals text", `data: {"provider":"other","choices":[{"delta":{"content":"other"}}]}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := stubServer(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.chunks+`data: {"usage":{"prompt_tokens":7,"completion_tokens":1,"cost":0.01}}
data: [DONE]
`)
			})
			c := llm.Client{BaseURL: gateway, HTTP: srv.Client(), Model: "vendor/demo", ProviderPolicy: llm.ProviderPolicy{Mode: "strict", Provider: "chosen"}}
			reply, err := c.Stream(t.Context(), nil, nil, func(string) { t.Error("showed text from a conflicting route") })
			u := reply.Usage
			if !errors.Is(err, llm.ErrProviderRoute) || reply.Content != "" || u.Details.RequestedProvider != "chosen" ||
				u.Details.Provider != "" || u.In != 7 || u.Out != 1 || u.CostPico == nil {
				t.Fatalf("reply %+v, error %v", reply, err)
			}
		})
	}
}

func TestStrictRouteAccounting(t *testing.T) {
	const usage = `"usage":{"prompt_tokens":7,"completion_tokens":1,"cost":0.01}`
	for _, tt := range []struct {
		route, actual string
		reject        bool
	}{
		{`"provider":"chosen","model":"vendor/demo"`, "chosen", false},
		{`"model":"vendor/demo"`, "", false},
		{`"provider":null,"model":null`, "", false},
		{`"provider":"","model":""`, "", true},
		{`"provider":"","model":"vendor/demo"`, "", true},
		{`"provider":"chosen","model":""`, "chosen", true},
		{`"provider":"other"`, "other", true},
		{`"provider":"chosen","model":"vendor/other"`, "chosen", true},
		{`"provider":"chosen","providerMetadata":{"gateway":{"routing":{"finalProvider":"other"}}}`, "", true},
		{`"provider":"bad supplier","model":"vendor/demo"`, "", true},
	} {
		for _, stream := range []bool{false, true} {
			srv := stubServer(func(w http.ResponseWriter, _ *http.Request) {
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {"+tt.route+`,"choices":[{"delta":{"content":"answer"}}]}`+"\ndata: {"+usage+"}\ndata: [DONE]\n")
					return
				}
				_, _ = io.WriteString(w, "{"+tt.route+","+usage+`,"choices":[{"message":{"content":"answer"}}]}`)
			})
			c := llm.Client{BaseURL: gateway, HTTP: srv.Client(), Model: "vendor/demo", ProviderPolicy: llm.ProviderPolicy{Mode: "strict", Provider: "chosen"}}
			var reply chat.ModelReply
			var err error
			var shown string
			if stream {
				reply, err = c.Stream(t.Context(), nil, nil, func(s string) { shown = s })
			} else {
				reply, err = c.Complete(t.Context(), nil, nil)
			}
			u := reply.Usage
			if u.In != 7 || u.Out != 1 || u.CostPico == nil || *u.CostPico != 10_000_000_000 || u.Details.Provider != tt.actual || u.Details.RequestedProvider != "chosen" {
				t.Fatalf("%s, stream=%t: %+v", tt.route, stream, u)
			}
			if tt.reject {
				if !errors.Is(err, llm.ErrProviderRoute) || reply.Content != "" || shown != "" || len(reply.ToolCalls) != 0 {
					t.Fatalf("rejected: %+v %q %v", reply, shown, err)
				}
			} else if err != nil || reply.Content != "answer" || (stream && shown != "answer") {
				t.Fatalf("accepted: %+v %q %v", reply, shown, err)
			}
		}
	}
}
