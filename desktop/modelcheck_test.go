package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestModelDraftNoWrites(t *testing.T) {
	const base = "https://ai-gateway.vercel.sh/v1"
	s, tok, _ := newServerSettings(t)
	if err := s.setImageSettings(base, "seed", "saved"); err != nil {
		t.Fatal(err)
	}
	tok.m[chatKeyAccount] = "chat"
	for _, tc := range []struct {
		name, kind, addr, key, want string
		status, calls               int
		ok                          bool
	}{
		{"saved", "img", base, "", "saved", 200, 2, true},
		{"draft", "img", base, "draft", "draft", 200, 2, true},
		{"chat", "chat", base, "", "chat", 200, 2, true},
		{"foreign", "img", "https://example.test/v1", "", "", 0, 0, false},
		{"wrong", "img", base, "bad", "bad", 401, 1, false},
		{"redirect", "img", base, "", "saved", 302, 1, false},
		{"rate", "img", base, "", "saved", 429, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.Body != nil || r.Header.Get("Authorization") != "Bearer "+tc.want || r.URL.Host != "ai-gateway.vercel.sh" {
					t.Fatal("unsafe request")
				}
				result := `{"balance":"0"}`
				if calls == 2 {
					result = `{"data":[{"id":"seed"}]}`
					if r.URL.Path != "/v1/models" {
						t.Error("catalog")
					}
				} else if r.URL.Path != "/v1/credits" {
					t.Error("auth")
				}
				if tc.status != 200 {
					result = "private-data"
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://other.invalid/"}}, Body: io.NopCloser(strings.NewReader(result))}, nil
			})}
			got := s.checkModelDraft(t.Context(), tc.kind, tc.addr, "seed", tc.key, hc)
			if got.OK != tc.ok || calls != tc.calls || strings.Contains(got.Note, "private-data") {
				t.Fatalf("check %+v calls %d", got, calls)
			}
			if tok.m[imageAccount(s.cfg.Images)] != "saved" || tok.m[chatKeyAccount] != "chat" {
				t.Fatal("saved keys changed")
			}
		})
	}
}
func TestSpeechModelMetadata(t *testing.T) {
	for _, v := range (&App{}).CloudVoices() {
		kind, _, _ := strings.Cut(v.ID, ":")
		if v.Model == "" || ttsModel[kind] != v.Model {
			t.Fatal("model mismatch", v.Label)
		}
	}
}
