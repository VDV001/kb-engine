package kbserver_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob/blobfs"
	"github.com/daniil/kb-engine/internal/adapter/httpapi"
	"github.com/daniil/kb-engine/internal/adapter/kbserver"
	"github.com/daniil/kb-engine/internal/adapter/mailbox"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/mail"
)

func TestMailClaimIsNeverGrantedByLegacyOrAmbiguousResponse(t *testing.T) {
	ctx := t.Context()
	b, err := blobfs.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := domain.NewUserID("alpha")
	if err != nil {
		t.Fatal(err)
	}
	box := mailbox.Store{Blob: b}
	message, err := domain.NewMailMessage("test", domain.MailPhone, []byte("sealed"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	message, err = box.Append(ctx, id, message)
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.MailHandler(mail.Service{Box: box}, t.Logf)
	legacy, lose := true, true
	c := kbserver.Client{
		URL: "https://kb.invalid", Token: "test",
		HTTP: &http.Client{Transport: claimTransport(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			if legacy {
				http.NotFound(rec, r)
			} else {
				handler.ServeHTTP(rec, r.WithContext(httpapi.WithMailCaller(r.Context(), id, domain.MailDesk)))
				if lose {
					lose = false
					return nil, errors.New("HTTP response lost")
				}
			}
			return rec.Result(), nil
		})},
	}
	if got, err := c.MailClaim(ctx, message.Seq()); got || err == nil {
		t.Fatalf("old server claim = %v, %v", got, err)
	}
	legacy = false
	if got, err := c.MailClaim(ctx, message.Seq()); got || err == nil {
		t.Fatalf("lost response claim = %v, %v", got, err)
	}
	if got, err := c.MailClaim(ctx, message.Seq()); got || err != nil {
		t.Fatalf("after server granted without successful response = %v, %v", got, err)
	}
}

type claimTransport func(*http.Request) (*http.Response, error)

func TestOzonSummaryClaimNeverFallsBackToLegacyClaim(t *testing.T) {
	c := kbserver.Client{
		URL: "https://kb.invalid", Token: "test",
		HTTP: &http.Client{Transport: claimTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/mail/ozon-summary-claims/42" {
				t.Fatalf("unexpected claim: %s %s", r.Method, r.URL.Path)
			}
			rec := httptest.NewRecorder()
			http.NotFound(rec, r)
			return rec.Result(), nil
		})},
	}
	if granted, err := c.MailClaimOzonSummary(t.Context(), 42); granted || err != nil {
		t.Fatalf("legacy server claim = %v, %v", granted, err)
	}
}

func (f claimTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
