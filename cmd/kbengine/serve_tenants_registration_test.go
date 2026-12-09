package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/adapter/userauth"
	"github.com/daniil/kb-engine/internal/domain"
)

type tenantCatalogFault struct {
	blob.Store
	key string
}

func (s *tenantCatalogFault) GetIfChanged(ctx context.Context, key, etag string) (blob.Object, error) {
	if key == s.key {
		return blob.Object{}, errors.New("synthetic object-store outage")
	}
	return s.Store.GetIfChanged(ctx, key, etag)
}

func TestTenantsNewRegistrationDoesNotReuseAnOldCatalogSnapshot(t *testing.T) {
	ctx := t.Context()
	f := newTenants(t)
	alpha, err := domain.NewUserID("alpha")
	if err != nil {
		t.Fatal(err)
	}
	store := &tenantCatalogFault{Store: f.store}
	var log bytes.Buffer
	h := tenantsHandler(ctx, store, &log)
	if rec := get(h, "/api/entries", f.tokA); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), secretA) {
		t.Fatalf("first registration could not read its own catalog: %d", rec.Code)
	}
	if _, err := userauth.Purge(ctx, f.store, alpha); err != nil {
		t.Fatal(err)
	}
	newToken, err := userauth.Add(ctx, f.store, alpha)
	if err != nil {
		t.Fatal(err)
	}
	h.(*tenants).reg.Invalidate()
	store.key = userauth.CatalogKey(alpha)

	if rec := get(h, "/api/entries", f.tokA); rec.Code != http.StatusUnauthorized {
		t.Errorf("old registration returned %d, want 401", rec.Code)
	}
	if rec := get(h, "/api/entries", newToken); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), secretA) {
		t.Errorf("new registration returned %d during outage, want 503 without the previous snapshot", rec.Code)
	}
	if rec := get(h, "/api/entries", f.tokB); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), secretB) {
		t.Errorf("neighbour could not read its own catalog during the outage: %d", rec.Code)
	}

	const freshMarker = "new-registration-fixture"
	store.key = ""
	obj, err := f.store.Get(ctx, userauth.CatalogKey(alpha))
	if err != nil {
		t.Fatal(err)
	}
	catalog := strings.ReplaceAll(writableCatalog, "Кеширование", freshMarker)
	if _, err := f.store.Put(ctx, userauth.CatalogKey(alpha), []byte(catalog), obj.ETag); err != nil {
		t.Fatal(err)
	}
	assertFresh := func() {
		t.Helper()
		rec := get(h, "/api/entries", newToken)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), freshMarker) || strings.Contains(rec.Body.String(), secretA) {
			t.Errorf("current registration returned %d, want its own confirmed snapshot", rec.Code)
		}
	}
	assertFresh()
	store.key = userauth.CatalogKey(alpha)
	var unregisteredCredential [sha256.Size]byte
	if _, err := h.(*tenants).handlerFor(alpha, unregisteredCredential); !errors.Is(err, errTenantRegistrationChanged) {
		t.Errorf("unregistered credential returned %v, want a registration error", err)
	}
	assertFresh()
	if strings.Contains(log.String(), f.tokA) || strings.Contains(log.String(), newToken) {
		t.Error("raw tenant credential appeared in the server log")
	}
}

type tenantCatalogReadStore struct {
	blob.Store
	read func(context.Context, string, string) (blob.Object, error)
}

func (s *tenantCatalogReadStore) GetIfChanged(ctx context.Context, key, etag string) (blob.Object, error) {
	return s.read(ctx, key, etag)
}

func TestTenantsOverlappingLoadsKeepNewRegistration(t *testing.T) {
	for _, tc := range []struct {
		name               string
		order              [2]int
		checkRegistryFirst bool
	}{
		{"new finishes first", [2]int{1, 0}, false},
		{"old finishes first", [2]int{0, 1}, false},
		{"registry changes before the next load", [2]int{0, 1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) { testOverlappingTenantLoads(t, tc.order, tc.checkRegistryFirst) })
	}
}

func testOverlappingTenantLoads(t *testing.T, order [2]int, checkRegistryFirst bool) {
	t.Helper()
	ctx := t.Context()
	f := newTenants(t)
	alpha, err := domain.NewUserID("alpha")
	if err != nil {
		t.Fatal(err)
	}
	key := userauth.CatalogKey(alpha)
	type loadGate struct {
		captured, release chan struct{}
		done              chan *httptest.ResponseRecorder
	}
	var gates [2]loadGate
	for i := range gates {
		gates[i] = loadGate{make(chan struct{}), make(chan struct{}), make(chan *httptest.ResponseRecorder, 1)}
	}
	var reads atomic.Int32
	var outage atomic.Bool
	h := tenantsHandler(ctx, &tenantCatalogReadStore{Store: f.store, read: func(ctx context.Context, k, etag string) (blob.Object, error) {
		if k == key {
			if outage.Load() {
				return blob.Object{}, errors.New("synthetic object-store outage")
			}
			if read := int(reads.Add(1)); read <= len(gates) {
				gate := gates[read-1]
				obj, err := f.store.GetIfChanged(ctx, k, etag)
				close(gate.captured)
				select {
				case <-gate.release:
				case <-ctx.Done():
					return blob.Object{}, ctx.Err()
				}
				if checkRegistryFirst && read == 1 {
					return blob.Object{}, errors.New("synthetic read failure after registration change")
				}
				return obj, err
			}
		}
		return f.store.GetIfChanged(ctx, k, etag)
	}}, io.Discard)
	start := func(index int, token string) {
		t.Helper()
		gate := gates[index]
		go func() { gate.done <- get(h, "/api/entries", token) }()
		select {
		case <-gate.captured:
		case <-time.After(5 * time.Second):
			t.Fatalf("registration %d did not start loading", index)
		}
	}
	start(0, f.tokA)
	if _, err := userauth.Purge(ctx, f.store, alpha); err != nil {
		t.Fatal(err)
	}
	token, err := userauth.Add(ctx, f.store, alpha)
	if err != nil {
		t.Fatal(err)
	}
	h.(*tenants).reg.Invalidate()
	if checkRegistryFirst {
		if _, ok := h.(*tenants).reg.Lookup(token); !ok {
			t.Fatal("current registration not recognized")
		}
	} else {
		start(1, token)
	}
	for _, index := range order {
		if checkRegistryFirst && index == 1 {
			start(index, token)
		}
		gate := gates[index]
		close(gate.release)
		select {
		case rec := <-gate.done:
			if index == 0 && (rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), secretA)) {
				t.Fatalf("superseded registration returned %d, want 401 without catalog data", rec.Code)
			}
			if index == 1 && (rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secretA)) {
				t.Fatalf("new registration did not load its own catalog: %d", rec.Code)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("registration %d did not finish loading", index)
		}
	}
	outage.Store(true)
	if rec := get(h, "/api/entries", token); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secretA) {
		t.Errorf("new registration returned %d after the overlapping loads, want its own cached catalog", rec.Code)
	}
}
