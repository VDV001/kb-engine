package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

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
	assertFresh()
	if strings.Contains(log.String(), f.tokA) || strings.Contains(log.String(), newToken) {
		t.Error("raw tenant credential appeared in the server log")
	}
}
