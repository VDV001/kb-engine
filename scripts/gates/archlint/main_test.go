package main

import (
	"strings"
	"testing"
)

func TestArchitectureRules(t *testing.T) {
	for _, test := range []struct {
		name, path, source, want string
	}{
		{"value construction", "desktop/example.go", `import d "github.com/daniil/kb-engine/internal/domain"; var v = d.Entity{ID:"x"}`, "use the constructor"},
		{"pointer construction", "desktop/example.go", `import "github.com/daniil/kb-engine/internal/domain"; var v = &domain.Entity{}`, "use the constructor"},
		{"zero value and DTO", "desktop/example.go", `import "github.com/daniil/kb-engine/internal/domain"; var v = domain.Entity{}; var dto = domain.Input{ID:"x"}`, ""},
		{"use case imports adapter", "internal/usecase/markets/example.go", `import "github.com/daniil/kb-engine/internal/adapter/ozon"`, "usecase imports adapter"},
		{"domain imports outer layer", "internal/domain/example.go", `import "github.com/daniil/kb-engine/internal/usecase/markets"`, "domain imports an outer layer"},
		{"unapproved sibling", "internal/usecase/markets/example.go", `import "github.com/daniil/kb-engine/internal/usecase/memory"`, "cross-module import"},
		{"approved sibling", "internal/usecase/memory/example.go", `import "github.com/daniil/kb-engine/internal/usecase/search"`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := inspect(test.path, []byte("package sample; "+test.source), map[string]bool{"Entity": true})
			if err != nil || (test.want == "" && len(got) != 0) ||
				(test.want != "" && !strings.Contains(strings.Join(got, "\n"), test.want)) {
				t.Fatalf("inspect = %v, %v; want %q", got, err, test.want)
			}
		})
	}
}
