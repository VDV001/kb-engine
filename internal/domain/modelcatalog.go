package domain

import (
	"maps"
	"strings"
	"unicode"
)

// ModelCatalog includes unpriced IDs because they can make a name ambiguous.
type ModelCatalog struct {
	ExactOnly        bool // старый кэш без полного списка ID и названий
	Prices           map[string]ModelPrice
	Tariffs          map[string]ModelTariff // presence takes precedence over Prices, even on estimation failure
	Names            map[string]string
	Capabilities     map[string]ModelCapabilities
	ReasoningEfforts map[string][]string // Explicitly supported levels by exact model ID.
}

// ModelCapabilities records only explicit support. A missing flag is unknown.
type ModelCapabilities struct {
	Tools            bool `json:"tools,omitempty"`
	ImageInput       bool `json:"imageInput,omitempty"`
	StructuredOutput bool `json:"structuredOutput,omitempty"`
	Reasoning        bool `json:"reasoning,omitempty"`
}

// ModelIndex resolves only complete names. An empty target marks a collision.
type ModelIndex struct {
	ids     map[string]string
	aliases map[string]string
}

func modelKey(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '-' || r == '_' || unicode.IsSpace(r)
	}), " ")
}

// Index returns the exact IDs and unambiguous aliases from this catalog snapshot.
func (c ModelCatalog) Index() ModelIndex {
	idx := ModelIndex{ids: maps.Clone(c.Names), aliases: map[string]string{}}
	if idx.ids == nil {
		idx.ids = map[string]string{}
	}
	for id := range c.Prices {
		idx.ids[id] = c.Names[id]
	}
	for id := range c.Tariffs {
		idx.ids[id] = c.Names[id]
	}
	if c.ExactOnly {
		return idx
	}
	for id, name := range idx.ids {
		_, slug, ok := strings.Cut(id, "/")
		if !ok {
			slug = id
		}
		for _, label := range []string{name, slug} {
			key := modelKey(label)
			if key == "" {
				continue
			}
			if other, exists := idx.aliases[key]; exists && other != id {
				idx.aliases[key] = ""
			} else {
				idx.aliases[key] = id
			}
		}
	}
	return idx
}

// Resolve returns the original string on a miss. A qualified ID is opaque.
func (idx ModelIndex) Resolve(model string) (string, bool) {
	if _, ok := idx.ids[model]; ok {
		return model, true
	}
	if !strings.Contains(model, "/") {
		if id := idx.aliases[modelKey(model)]; id != "" {
			return id, true
		}
	}
	return model, false
}
