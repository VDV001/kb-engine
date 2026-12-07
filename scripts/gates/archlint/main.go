// Command archlint checks the Go package boundaries declared in ADR-0001.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const module = "github.com/daniil/kb-engine/internal/"
const domain = module + "domain"
const usecase = module + "usecase/"
const adapter = module + "adapter/"

// Existing intentional dependencies, each on the owning use case's API.
var sharedUsecases = map[string]string{
	"chat":   "versions", // versions owns selection and version errors
	"memory": "search",   // search owns vector comparison
	"usage":  "chat",     // usage decorates the chat model port
}

func main() {
	protected, err := protectedDomainTypes()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	failed := false
	for _, path := range os.Args[1:] {
		body, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		findings, err := inspect(path, body, protected)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, finding := range findings {
			fmt.Fprintln(os.Stderr, finding)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

// Exported structs with private fields own domain state. Public input and
// result records remain constructible, as do zero values used with errors.
func protectedDomainTypes() (map[string]bool, error) {
	files, err := filepath.Glob("internal/domain/*.go")
	if err != nil {
		return nil, err
	}
	types := make(map[string]bool)
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, declaration := range tree.Decls {
			group, ok := declaration.(*ast.GenDecl)
			if !ok || group.Tok != token.TYPE {
				continue
			}
			for _, spec := range group.Specs {
				typ := spec.(*ast.TypeSpec)
				body, ok := typ.Type.(*ast.StructType)
				if !ok || !typ.Name.IsExported() {
					continue
				}
				for _, field := range body.Fields.List {
					for _, name := range field.Names {
						if !name.IsExported() {
							types[typ.Name.Name] = true
						}
					}
				}
			}
		}
	}
	return types, nil
}

func inspect(path string, body []byte, protected map[string]bool) ([]string, error) {
	files := token.NewFileSet()
	tree, err := parser.ParseFile(files, path, body, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var findings []string
	report := func(pos token.Pos, message string) {
		findings = append(findings, fmt.Sprintf("%s: %s", files.Position(pos), message))
	}
	path = filepath.ToSlash(filepath.Clean(path))
	inDomain := strings.HasPrefix(path, "internal/domain/")
	relative, inUsecase := strings.CutPrefix(path, "internal/usecase/")
	owner, _, _ := strings.Cut(relative, "/")
	production := !strings.HasSuffix(path, "_test.go")
	domainAlias := ""
	for _, spec := range tree.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		switch {
		case imported == domain:
			domainAlias = "domain"
			if spec.Name != nil {
				domainAlias = spec.Name.Name
			}
			if !inDomain && domainAlias == "." {
				report(spec.Pos(), "DDD: qualify imports of domain types")
			}
		case inDomain && (strings.HasPrefix(imported, adapter) || strings.HasPrefix(imported, usecase)):
			report(spec.Pos(), "CA: domain imports an outer layer")
		case inUsecase && production && strings.HasPrefix(imported, adapter):
			report(spec.Pos(), "CA: usecase imports adapter")
		case inUsecase && production && strings.HasPrefix(imported, usecase):
			importedModule, _, _ := strings.Cut(strings.TrimPrefix(imported, usecase), "/")
			if importedModule != owner && sharedUsecases[owner] != importedModule {
				report(spec.Pos(), "CA: cross-module import of "+importedModule)
			}
		}
	}
	if inDomain || domainAlias == "" || domainAlias == "." {
		return findings, nil
	}
	isProtected := func(literal *ast.CompositeLit) bool {
		selector, ok := literal.Type.(*ast.SelectorExpr)
		if !ok || !protected[selector.Sel.Name] {
			return false
		}
		qualifier, ok := selector.X.(*ast.Ident)
		return ok && qualifier.Name == domainAlias
	}
	ast.Inspect(tree, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.UnaryExpr:
			if literal, ok := value.X.(*ast.CompositeLit); value.Op == token.AND && ok && isProtected(literal) {
				report(literal.Pos(), "DDD: use the constructor for the domain type")
				return false
			}
		case *ast.CompositeLit:
			if len(value.Elts) > 0 && isProtected(value) {
				report(value.Pos(), "DDD: use the constructor for the domain type")
			}
		}
		return true
	})
	return findings, nil
}
