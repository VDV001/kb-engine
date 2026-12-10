package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/userauth"
	"github.com/daniil/kb-engine/internal/domain"
)

const ozonCommandPath = "/api/mail/ozon-summary-command-v1"

func TestOzonCommandUsesAuthenticatedPhone(t *testing.T) {
	f := newTenants(t)
	device, phone := addPhone(t, f, f.tokA)
	otherDevice, otherPhone := addPhone(t, f, f.tokA)
	_, foreignPhone := addPhone(t, f, f.tokB)
	body := fmt.Sprintf(`{"sealed":%q,"device":%q,"from":"desk","sender":%q}`, sealed, otherDevice, otherDevice)

	assertCommandPost(t, f.h, ozonCommandPath, body, "", http.StatusUnauthorized)
	assertCommandPost(t, f.h, ozonCommandPath, body, f.tokA, http.StatusForbidden)
	assertCommandPost(t, f.h, ozonCommandPath, body, phone, http.StatusCreated)
	assertCommandPost(t, f.h, ozonCommandPath, body, phone, http.StatusCreated)
	assertCommandPost(t, f.h, ozonCommandPath, body, otherPhone, http.StatusCreated)
	assertCommandPost(t, f.h, ozonCommandPath, body, foreignPhone, http.StatusCreated)

	if got := mailOf(t, f, f.tokA, "0"); len(got.Messages) != 2 {
		t.Fatalf("mailbox: got %d messages, want one per phone", len(got.Messages))
	}
	got, err := f.store.Get(t.Context(), "users/alpha/mail/log.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(got.Data)), "\n"); len(lines) != 2 ||
		!strings.Contains(lines[0], fmt.Sprintf(`"device":%q`, device)) ||
		!strings.Contains(lines[1], fmt.Sprintf(`"device":%q`, otherDevice)) {
		t.Fatalf("expected one server-attributed row per phone, got %s", got.Data)
	}

	assertCommandPost(t, f.h, "/api/mail/ozon-summary-claims/1", "", phone, http.StatusForbidden)
	ordinary := do(f.h, http.MethodPost, "/api/mail/claims/1", "", f.tokA)
	if ordinary.Code != http.StatusOK || !strings.Contains(ordinary.Body.String(), `"granted":false`) {
		t.Fatalf("ordinary claim granted Ozon command: %d %s", ordinary.Code, ordinary.Body.String())
	}
	assertCommandClaim(t, f.h, 2, f.tokB, false)
	assertCommandClaim(t, f.h, 1, f.tokA, true)
	assertCommandClaim(t, f.h, 1, f.tokA, false)
	assertCommandClaim(t, f.h, 2, f.tokA, false) // same ciphertext was already claimed
}

func TestOzonCommandClaimChecksFreshRevocation(t *testing.T) {
	f := newTenants(t)
	device, phone := addPhone(t, f, f.tokA)
	otherDevice, _ := addPhone(t, f, f.tokA)
	body := fmt.Sprintf(`{"sealed":%q,"device":%q}`, sealed, otherDevice)
	assertCommandPost(t, f.h, "/api/mail/c-1", body, phone, http.StatusCreated)
	assertCommandPost(t, f.h, ozonCommandPath, body, phone, http.StatusCreated)

	// Another server revokes the device. The first server's auth cache was
	// populated before revocation.
	otherServer := tenantsHandler(t.Context(), f.store, io.Discard)
	if got := do(otherServer, http.MethodDelete, "/api/mail/devices/"+device, "", f.tokA); got.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", got.Code, got.Body.String())
	}
	assertCommandClaim(t, f.h, 2, f.tokA, false)
	assertCommandPost(t, f.h, ozonCommandPath, body, phone, http.StatusForbidden)
	assertCommandClaim(t, f.h, 1, f.tokA, false)
	ordinary := do(f.h, http.MethodPost, "/api/mail/claims/1", "", f.tokA)
	if ordinary.Code != http.StatusOK || !strings.Contains(ordinary.Body.String(), `"granted":true`) {
		t.Fatalf("ordinary claim denied: %d %s", ordinary.Code, ordinary.Body.String())
	}
}

func TestOzonCommandClaimRejectsLegacyAndForeignDevice(t *testing.T) {
	f := newTenants(t)
	_, phone := addPhone(t, f, f.tokA)
	foreignDevice, foreignPhone := addPhone(t, f, f.tokB)
	credential := sha256.Sum256([]byte(foreignPhone))
	raw := fmt.Sprintf(
		`{"seq":1,"chat":"ozon-summary-command-v1","from":"phone","sealed":%q}
{"seq":2,"chat":"ozon-summary-command-v1","from":"phone","sealed":%q,"phone_source":{"device":%q,"credential":%q}}
`, sealed, sealed, foreignDevice, base64.StdEncoding.EncodeToString(credential[:]))
	if _, err := f.store.Put(t.Context(), "users/alpha/mail/log.jsonl", []byte(raw), ""); err != nil {
		t.Fatal(err)
	}
	assertCommandClaim(t, f.h, 1, f.tokA, false)
	assertCommandClaim(t, f.h, 2, f.tokA, false)
	assertCommandPost(t, f.h, ozonCommandPath, fmt.Sprintf(`{"sealed":%q}`, sealed), phone, http.StatusCreated)
	assertCommandClaim(t, f.h, 3, f.tokA, true)
}

func TestOzonCommandClaimRejectsReissuedDeviceID(t *testing.T) {
	f := newTenants(t)
	device, phone := addPhone(t, f, f.tokA)
	assertCommandPost(t, f.h, ozonCommandPath, fmt.Sprintf(`{"sealed":%q}`, sealed), phone, http.StatusCreated)

	id, err := domain.NewUserID("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if err := userauth.RevokeDevice(t.Context(), f.store, id, device); err != nil {
		t.Fatal(err)
	}
	replacement, _, err := userauth.AddDevice(t.Context(), f.store, id)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := f.store.Get(t.Context(), userauth.DevicesKey)
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(string(reg.Data), replacement, device, 1)
	if _, err := f.store.Put(t.Context(), userauth.DevicesKey, []byte(raw), reg.ETag); err != nil {
		t.Fatal(err)
	}
	assertCommandClaim(t, f.h, 1, f.tokA, false)
}

func TestOzonCommandClaimChecksDeviceAndCredentialTogether(t *testing.T) {
	f := newTenants(t)
	device, _ := addPhone(t, f, f.tokA)
	_, otherPhone := addPhone(t, f, f.tokA)
	credential := sha256.Sum256([]byte(otherPhone))
	raw := fmt.Sprintf(
		`{"seq":1,"chat":"ozon-summary-command-v1","from":"phone","sealed":%q,"phone_source":{"device":%q,"credential":%q}}
`, sealed, device, base64.StdEncoding.EncodeToString(credential[:]))
	if _, err := f.store.Put(t.Context(), "users/alpha/mail/log.jsonl", []byte(raw), ""); err != nil {
		t.Fatal(err)
	}
	assertCommandClaim(t, f.h, 1, f.tokA, false)
}

func TestOzonCommandClaimFailsClosedOnRegistryOutage(t *testing.T) {
	f := newTenants(t)
	_, phone := addPhone(t, f, f.tokA)
	assertCommandPost(t, f.h, ozonCommandPath, fmt.Sprintf(`{"sealed":%q}`, sealed), phone, http.StatusCreated)

	reader := tenantsHandler(t.Context(), commandRegistryDown{f.store}, io.Discard)
	assertCommandPost(t, reader, "/api/mail/ozon-summary-claims/1", "", f.tokA, http.StatusServiceUnavailable)
	assertCommandClaim(t, f.h, 1, f.tokA, true)
}

type commandRegistryDown struct{ blob.Store }

func (s commandRegistryDown) Get(ctx context.Context, key string) (blob.Object, error) {
	if key == userauth.DevicesKey {
		return blob.Object{}, blob.ErrTransient
	}
	return s.Store.Get(ctx, key)
}

func TestOzonCommandClaimReportsRegistryOutageAfterReservation(t *testing.T) {
	f := newTenants(t)
	_, phone := addPhone(t, f, f.tokA)
	assertCommandPost(t, f.h, ozonCommandPath, fmt.Sprintf(`{"sealed":%q}`, sealed), phone, http.StatusCreated)
	store := &commandRegistryFailsAfterReceipt{Store: f.store}
	reader := tenantsHandler(t.Context(), store, io.Discard)
	assertCommandPost(t, reader, "/api/mail/ozon-summary-claims/1", "", f.tokA, http.StatusServiceUnavailable)
	assertCommandClaim(t, f.h, 1, f.tokA, false) // the ambiguous reservation cannot execute again
}

type commandRegistryFailsAfterReceipt struct {
	blob.Store
	done bool
}

func (s *commandRegistryFailsAfterReceipt) Get(ctx context.Context, key string) (blob.Object, error) {
	if s.done && key == userauth.DevicesKey {
		return blob.Object{}, blob.ErrTransient
	}
	return s.Store.Get(ctx, key)
}

func (s *commandRegistryFailsAfterReceipt) Put(ctx context.Context, key string, data []byte, match string) (string, error) {
	etag, err := s.Store.Put(ctx, key, data, match)
	if err == nil && strings.HasPrefix(key, "users/alpha/mail/ozon-summary-claims/") {
		s.done = true
	}
	return etag, err
}

func TestOzonCommandClaimChecksRevocationDuringReservation(t *testing.T) {
	f := newTenants(t)
	device, phone := addPhone(t, f, f.tokA)
	assertCommandPost(t, f.h, ozonCommandPath, fmt.Sprintf(`{"sealed":%q}`, sealed), phone, http.StatusCreated)

	store := revokeDuringCommandClaim{Store: f.store, revoke: func() {
		if got := do(f.h, http.MethodDelete, "/api/mail/devices/"+device, "", f.tokA); got.Code != http.StatusNoContent {
			t.Fatalf("revoke: %d %s", got.Code, got.Body.String())
		}
	}}
	reader := tenantsHandler(t.Context(), store, io.Discard)
	assertCommandClaim(t, reader, 1, f.tokA, false)
}

type revokeDuringCommandClaim struct {
	blob.Store
	revoke func()
}

func (s revokeDuringCommandClaim) Put(ctx context.Context, key string, data []byte, match string) (string, error) {
	etag, err := s.Store.Put(ctx, key, data, match)
	if err == nil && strings.HasPrefix(key, "users/alpha/mail/ozon-summary-claims/") {
		s.revoke()
	}
	return etag, err
}

func assertCommandPost(t *testing.T, h http.Handler, path, body, token string, status int) {
	t.Helper()
	if got := do(h, http.MethodPost, path, body, token); got.Code != status {
		t.Fatalf("POST %s: %d %s, want %d", path, got.Code, got.Body.String(), status)
	}
}

func assertCommandClaim(t *testing.T, h http.Handler, seq int64, token string, granted bool) {
	t.Helper()
	got := do(h, http.MethodPost, fmt.Sprintf("/api/mail/ozon-summary-claims/%d", seq), "", token)
	if want := fmt.Sprintf(`"granted":%t`, granted); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), want) {
		t.Fatalf("claim %d: %d %s, want %s", seq, got.Code, got.Body.String(), want)
	}
}
