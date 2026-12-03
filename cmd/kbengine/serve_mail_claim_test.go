package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestMailboxClaimRequiresOwnerAndSupportsOneGrant(t *testing.T) {
	f := newTenants(t)
	_, phone := addPhone(t, f, f.tokA)
	if rec := do(f.h, http.MethodPost, "/api/mail/c-1", `{"sealed":"`+sealed+`"}`, phone); rec.Code != http.StatusCreated {
		t.Fatalf("phone post: %d %s", rec.Code, rec.Body.String())
	}
	const path = "/api/mail/claims/1"
	if got := do(f.h, http.MethodPost, path, "", phone); got.Code != http.StatusForbidden {
		t.Fatalf("phone claim: %d %s, want 403", got.Code, got.Body.String())
	}
	for _, tc := range []struct {
		token string
		want  string
	}{{f.tokB, `"granted":false`}, {f.tokA, `"granted":true`}, {f.tokA, `"granted":false`}} {
		got := do(f.h, http.MethodPost, path, "", tc.token)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), tc.want) {
			t.Errorf("claim: %d %s, want %s", got.Code, got.Body.String(), tc.want)
		}
	}
	for _, path := range []string{"/api/mail/claims/0", "/api/mail/claims/not-a-number"} {
		if got := do(f.h, http.MethodPost, path, "", f.tokA); got.Code != http.StatusBadRequest {
			t.Errorf("bad claim %s: %d %s", path, got.Code, got.Body.String())
		}
	}
}
