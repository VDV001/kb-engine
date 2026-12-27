package domain_test

import (
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestCatalogIdentity(t *testing.T) {
	const id = "meta/muse-ember-1.1"
	catalog := domain.ModelCatalog{Names: map[string]string{id: "Evening Star"}}
	index := catalog.Index()
	for _, name := range []string{id, "Muse Ember 1.1", "MUSE_Ember  1.1", "Evening Star"} {
		if got, ok := index.Resolve(name); !ok || got != id {
			t.Errorf("%q -> %q, %v", name, got, ok)
		}
	}
	catalog.Names["other/id"] = "Muse Ember 1.1"
	catalog.Names["third/evening-star"] = ""
	index = catalog.Index()
	for _, name := range []string{"Muse Ember 1.1", "Evening Star", "private/muse-ember-1.1", "Muse Ember 1", "META/muse-ember-1.1", ""} {
		if got, ok := index.Resolve(name); ok || got != name {
			t.Errorf("%q -> %q, %v", name, got, ok)
		}
	}
	if got, ok := index.Resolve(id); !ok || got != id {
		t.Fatal("exact ID lost in collision")
	}
}
