package llm_test

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/usecase/chat"
)

func TestComparisonOnePOSTOnRedirectOrStreamRefusal(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusBadRequest, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			n := 0
			s := stubServer(func(w http.ResponseWriter, r *http.Request) {
				n++
				var body map[string]any
				if err := json.UnmarshalRead(r.Body, &body); err != nil {
					t.Fatal(err)
				}
				if _, exists := body["tools"]; exists || r.Method != http.MethodPost {
					t.Fatal("comparison request enables tools")
				}
				w.Header().Set("Location", "https://inert.invalid/")
				w.WriteHeader(status)
			})
			c := llm.Client{BaseURL: s.URL, HTTP: s.Client(), Model: "example/model"}
			got, err := c.Compare(t.Context(), []chat.ModelMessage{{Role: chat.RoleUser, Content: "пример"}}, true)
			if err == nil || got.Code != status || n != 1 || got.First != nil {
				t.Fatal(got, err, n)
			}
		})
	}
}

func TestComparisonMeasuresOnlyActualStreamLatency(t *testing.T) {
	for _, streamed := range []bool{false, true} {
		s := stubServer(func(w http.ResponseWriter, _ *http.Request) {
			if !streamed {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"answer"},"finish_reason":"stop"}]}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}]}
data: {"usage":{"prompt_tokens":10,"completion_tokens":4,"cost":0.000001}}
data: [DONE]
`)
		})
		c := llm.Client{BaseURL: s.URL, HTTP: s.Client(), Model: "example/model"}
		got, err := c.Compare(t.Context(), nil, true)
		if err != nil || got.Code != 200 || (got.First != nil) != streamed || got.Reply.Finish != "stop" {
			t.Fatal(got, err)
		}
		if streamed && (!got.Reply.Usage.Counted || got.Reply.Usage.CostPico == nil || *got.First > got.Total) {
			t.Fatal(got)
		}
	}
}
