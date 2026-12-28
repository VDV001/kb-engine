package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
)

func TestCheckOzonDeactivatedKey(t *testing.T) {
	client := ozon.Client{BaseURL: ozon.DefaultURL, HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		const body = `{"message":"Api-Key is deactivated, use another one or generate a new one","detail":"private-detail"}`
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	check := checkOzon(t.Context(), client, "Магазин", errOzonSellerKeyDeactivated.Error())
	if check.OK || check.Unavailable {
		t.Fatalf("deactivated key treated as accepted or offline: %+v", check)
	}
	draft := (&App{}).checkOzonCredentials(t.Context(), checkEndpoints{Ozon: client.BaseURL, HTTP: client.HTTP}, "42", "test-key")
	if draft.OK || draft.Unavailable || !strings.Contains(draft.Note, "введите его в эту форму") || strings.Contains(draft.Note, "Заменить ключ") {
		t.Fatalf("incorrect guidance for a draft key: %+v", draft)
	}
	for _, note := range []string{
		check.Note,
		ozonErr("Магазин", ozon.ErrKeyDeactivated).Error(),
		returnsErr("Магазин", ozon.ErrKeyDeactivated),
		economyErr("Магазин", ozon.ErrKeyDeactivated),
		transitWarning(1, 0, ozon.ErrKeyDeactivated),
		managementOzonLoadError(ozon.ErrKeyDeactivated).Error(),
	} {
		if !strings.Contains(note, "деактивирован (403)") || !strings.Contains(note, "Заменить ключ") ||
			strings.Contains(note, "private-detail") || strings.Contains(note, "Api-Key") {
			t.Errorf("incorrect access guidance: %q", note)
		}
	}
}

func sellerKeyProbe(t *testing.T, status int, during func()) checkEndpoints {
	t.Helper()
	ep := liveEndpoints()
	ep.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != ozon.DefaultURL+"/v4/product/info/stocks" || r.Method != http.MethodPost ||
			r.Header.Get("Client-Id") != "42" || r.Header.Get("Api-Key") != "new-secret" {
			t.Fatal("unexpected Seller request")
		}
		if during != nil {
			during()
		}
		body := `{"items":[],"total":0}`
		if status != http.StatusOK {
			body = `{"message":"new-secret"}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	return ep
}

func TestReplaceOzonSellerKey(t *testing.T) {
	f, tokens, _ := newServerSettings(t)
	a := &App{settings: f}
	row, err := f.AddOzon("Магазин", "42", "old-secret", true)
	if err != nil {
		t.Fatal(err)
	}
	account := connKeyAccount(row.ID)
	f.shopLoads.put(row.ID, shopLoad{Name: "history"})
	writes := 0
	tokens.touch = func() { writes++ }
	for _, status := range []int{401, 403, 429, 500} {
		_, err := a.replaceOzonSellerKey(t.Context(), sellerKeyProbe(t, status, nil), row.ID, "new-secret")
		if err == nil || strings.ContainsAny(err.Error(), "ёЁ") || strings.Contains(err.Error(), "secret") ||
			writes != 0 || tokens.m[account] != "old-secret" {
			t.Fatalf("unsafe replacement on HTTP %d", status)
		}
	}
	ep := sellerKeyProbe(t, http.StatusOK, func() {
		if writes != 0 || tokens.m[account] != "old-secret" {
			t.Fatal("key changed before verification")
		}
	})
	got, err := a.replaceOzonSellerKey(t.Context(), ep, row.ID, " new-secret ")
	if err != nil || got.ID != row.ID || !got.OK || !got.Share || !got.Enabled || got.Name != row.Name ||
		writes != 1 || tokens.m[account] != "new-secret" {
		t.Fatalf("replacement failed: %v", err)
	}
	if load, ok := f.shopLoads.get(row.ID); !ok || load.Name != "history" {
		t.Fatal("lost shop history")
	}
}

func TestReplaceOzonSellerKeyPreconditions(t *testing.T) {
	f, tokens, _ := newServerSettings(t)
	a := &App{settings: f}
	row, err := f.AddOzon("Магазин", "42", "old-secret", true)
	if err != nil {
		t.Fatal(err)
	}
	account := connKeyAccount(row.ID)
	blocked := sellerKeyProbe(t, 200, func() { t.Fatal("unexpected probe") })
	for _, input := range []struct{ id, key string }{{"missing", "new-secret"}, {row.ID, " "}} {
		if _, err := a.replaceOzonSellerKey(t.Context(), blocked, input.id, input.key); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	tokens.getErr = errors.New("old-secret")
	if _, err := a.replaceOzonSellerKey(t.Context(), blocked, row.ID, "new-secret"); err == nil ||
		strings.Contains(err.Error(), "secret") || tokens.m[account] != "old-secret" {
		t.Fatal("unsafe keychain read failure")
	}
	tokens.getErr = nil
	delete(tokens.m, account)
	if err := f.updateConfig(func(cfg *desktopconfig.Config) { cfg.Connections[0].Enabled = false }); err != nil {
		t.Fatal(err)
	}
	got, err := a.replaceOzonSellerKey(t.Context(), sellerKeyProbe(t, 200, nil), row.ID, "new-secret")
	if err != nil || got.Enabled || !got.Share || tokens.m[account] != "new-secret" {
		t.Fatalf("failed to restore missing key for disabled cabinet: %v", err)
	}
}

func TestReplaceOzonSellerKeyConflict(t *testing.T) {
	for _, change := range []string{"delete", "change account", "replace key", "remove key", "locked", "write failure"} {
		t.Run(change, func(t *testing.T) {
			f, tokens, _ := newServerSettings(t)
			f.tokens = newCachedTokens(tokens)
			row, err := f.AddOzon("Магазин", "42", "old-secret", false)
			if err != nil {
				t.Fatal(err)
			}
			account := connKeyAccount(row.ID)
			writes := 0
			tokens.touch = func() { writes++ }
			want := "old-secret"
			ep := sellerKeyProbe(t, 200, func() {
				switch change {
				case "delete":
					if err := f.updateConfig(func(cfg *desktopconfig.Config) { cfg.Connections = nil }); err != nil {
						t.Fatal(err)
					}
				case "change account":
					cfg, err := desktopconfig.Read(f.path)
					if err != nil {
						t.Fatal(err)
					}
					cfg.Connections[0].Account = "43"
					if err := desktopconfig.Write(f.path, cfg); err != nil {
						t.Fatal(err)
					}
				case "replace key":
					want = "other-secret"
					tokens.m[account] = want
				case "remove key":
					want = ""
					delete(tokens.m, account)
				case "locked":
					tokens.getErr = errors.New("old-secret")
				case "write failure":
					tokens.fail = errors.New("new-secret")
				}
			})
			a := &App{settings: f}
			_, err = a.replaceOzonSellerKey(t.Context(), ep, row.ID, "new-secret")
			if err == nil || strings.Contains(err.Error(), "secret") || writes != 0 || tokens.m[account] != want {
				t.Fatal("stale or unsafe replacement")
			}
		})
	}
}

type ozonReadbackFailureTokens struct {
	*fakeTokens
	unreadable bool
}

func (s *ozonReadbackFailureTokens) Set(account, key string) error {
	if err := s.fakeTokens.Set(account, key); err != nil {
		return err
	}
	if s.unreadable {
		s.getErr = errors.New("fixture could not read new-secret")
	}
	return errors.New("fixture write check failed for new-secret")
}

func TestReplaceOzonSellerKeyWriteReadback(t *testing.T) {
	for _, tc := range []struct {
		name       string
		unreadable bool
	}{
		{"new key confirmed", false},
		{"could not confirm write", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tokens, _ := newServerSettings(t)
			row, err := f.AddOzon("Магазин", "42", "old-secret", false)
			if err != nil {
				t.Fatal(err)
			}
			f.tokens = newCachedTokens(&ozonReadbackFailureTokens{fakeTokens: tokens, unreadable: tc.unreadable})
			a := &App{settings: f}
			got, err := a.replaceOzonSellerKey(t.Context(), sellerKeyProbe(t, http.StatusOK, nil), row.ID, "new-secret")
			if tc.unreadable {
				if err == nil || !strings.Contains(err.Error(), "не удалось подтвердить сохранение") ||
					strings.Contains(err.Error(), "new-secret") {
					t.Fatal("ambiguous write must have a safe diagnostic")
				}
			} else if err != nil || got.ID != row.ID || !got.OK {
				t.Fatalf("confirmed write should be treated as success: %v", err)
			}
			if tokens.m[connKeyAccount(row.ID)] != "new-secret" {
				t.Fatal("the verified write was replaced")
			}
		})
	}
}

func TestOzonAdsConfirmsReplacementAfterReadbackError(t *testing.T) {
	f, tokens, _ := newServerSettings(t)
	const id = "ozads-qa"
	addAdsTestConnection(t, f, id)
	f.tokens = newCachedTokens(&ozonReadbackFailureTokens{fakeTokens: tokens})
	got, err := f.replaceOzonAdsSecret(t.Context(), adsCredentialsEndpoint(t), id, "new-secret")
	if err != nil || got.ID != id || !got.OK || tokens.m[connKeyAccount(id)] != "new-secret" {
		t.Fatal("verified Performance key was not confirmed")
	}
}
