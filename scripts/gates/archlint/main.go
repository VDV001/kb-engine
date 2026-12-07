// Command archlint checks the Go package boundaries declared in ADR-0001.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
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
		addProtectedTypes(types, tree.Decls)
	}
	return types, nil
}

func addProtectedTypes(types map[string]bool, declarations []ast.Decl) {
	for _, declaration := range declarations {
		group, ok := declaration.(*ast.GenDecl)
		if !ok || group.Tok != token.TYPE {
			continue
		}
		for _, spec := range group.Specs {
			typ := spec.(*ast.TypeSpec)
			body, ok := typ.Type.(*ast.StructType)
			if ok && typ.Name.IsExported() && slices.ContainsFunc(body.Fields.List, hasPrivateField) {
				types[typ.Name.Name] = true
			}
		}
	}
}

func hasPrivateField(field *ast.Field) bool {
	return slices.ContainsFunc(field.Names, func(name *ast.Ident) bool { return !name.IsExported() })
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
	owner := usecaseOwner(path)
	domainAlias := inspectImports(tree.Imports, inDomain, owner, report)
	if !inDomain && domainAlias != "" && domainAlias != "." {
		inspectDomainConstruction(tree, domainAlias, protected, report)
	}
	return findings, nil
}

func usecaseOwner(path string) string {
	relative, found := strings.CutPrefix(path, "internal/usecase/")
	if !found || strings.HasSuffix(path, "_test.go") {
		return ""
	}
	owner, _, _ := strings.Cut(relative, "/")
	return owner
}

func inspectImports(imports []*ast.ImportSpec, inDomain bool, owner string, report func(token.Pos, string)) string {
	domainAlias := ""
	for _, spec := range imports {
		// ParseFile already rejects invalid import strings.
		imported, _ := strconv.Unquote(spec.Path.Value)
		if imported == domain {
			domainAlias = "domain"
			if spec.Name != nil {
				domainAlias = spec.Name.Name
			}
			if !inDomain && domainAlias == "." {
				report(spec.Pos(), "DDD: qualify imports of domain types")
			}
			continue
		}
		if violation := importViolation(imported, inDomain, owner); violation != "" {
			report(spec.Pos(), violation)
		}
	}
	return domainAlias
}

func importViolation(imported string, inDomain bool, owner string) string {
	outsideDomain := strings.HasPrefix(imported, adapter) || strings.HasPrefix(imported, usecase)
	if inDomain && outsideDomain {
		return "CA: domain imports an outer layer"
	}
	if owner == "" {
		return ""
	}
	if strings.HasPrefix(imported, adapter) {
		return "CA: usecase imports adapter"
	}
	if relative, found := strings.CutPrefix(imported, usecase); found {
		importedModule, _, _ := strings.Cut(relative, "/")
		if importedModule != owner && sharedUsecases[owner] != importedModule {
			return "CA: cross-module import of " + importedModule
		}
	}
	return ""
}

func inspectDomainConstruction(tree *ast.File, alias string, protected map[string]bool, report func(token.Pos, string)) {
	ast.Inspect(tree, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.UnaryExpr:
			if literal, ok := value.X.(*ast.CompositeLit); value.Op == token.AND && ok && protectedLiteral(literal, alias, protected) {
				report(literal.Pos(), "DDD: use the constructor for the domain type")
				return false
			}
		case *ast.CompositeLit:
			if len(value.Elts) > 0 && protectedLiteral(value, alias, protected) {
				report(value.Pos(), "DDD: use the constructor for the domain type")
			}
		}
		return true
	})
}

func protectedLiteral(literal *ast.CompositeLit, alias string, protected map[string]bool) bool {
	selector, ok := literal.Type.(*ast.SelectorExpr)
	if !ok || !protected[selector.Sel.Name] {
		return false
	}
	qualifier, ok := selector.X.(*ast.Ident)
	return ok && qualifier.Name == alias
}
