package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This guard is intentionally partial: field values are grouped by name and later field writes are not traced;
// generic parameters follow same-package direct calls only (not cross-package callers or method values), and
// unknown interfaces, disk caches and Flight keys are outside the walk. Allowed public prefixes do not validate
// suffixes; the legacy sentiment read key still allows writes. PrivateKey error control flow is not proved.
// Sentiment owner changes/whitespace misconfiguration and rollback freshness are not covered by this guard.
// Only files in the host build are type-checked. ParseDir and ast.Object remain in use.
// Remember callers are checked before trusting its key parameter.
var cacheKeyPrefixes = []string{"public:", "private:options:v1:", "ohlcv:", "quiver:", "agentwatch:", "official:", "news-translations:", "market:", "research:", "sentiment:digest"}

type cacheKeyParam struct {
	name  string
	index int
}

type cacheKeyGraph struct {
	globals map[string]ast.Expr
	defs    map[*ast.Object][]ast.Expr
	funcs   map[string]*ast.FuncDecl
	calls   map[string][]*ast.CallExpr
	params  map[*ast.Object]cacheKeyParam
	fields  map[string][]ast.Expr
	trusted map[*ast.Object]bool
	types   *types.Info
}

func cacheCallName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	case *ast.IndexExpr:
		return cacheCallName(v.X)
	case *ast.IndexListExpr:
		return cacheCallName(v.X)
	}
	return ""
}

// Use the toolchain's export data so receiver checks resolve aliases, selectors and factory results.
func cacheScopeImporter(t *testing.T) types.Importer {
	t.Helper()
	cmd := exec.Command("sh", "../../scripts/go.sh", "list", "-deps", "-export", "-json", "./internal/...", "./cmd/...")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("load cache guard types: %v\n%s", err, stderr.String())
	}
	exports := map[string]string{}
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var pkg struct{ ImportPath, Export string }
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[pkg.ImportPath] = pkg.Export
	}
	return importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
}

func cacheScopePath(path string) string {
	root, _ := filepath.Abs("../..")
	full, _ := filepath.Abs(path)
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func TestCacheKeysHaveScope(t *testing.T) {
	fset := token.NewFileSet()
	imp := cacheScopeImporter(t)
	for _, root := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			packages, err := parser.ParseDir(fset, path, func(info fs.FileInfo) bool {
				if !strings.HasSuffix(info.Name(), ".go") || strings.HasSuffix(info.Name(), "_test.go") {
					return false
				}
				matches, err := build.Default.MatchFile(path, info.Name())
				return err == nil && matches
			}, 0)
			if err != nil {
				return err
			}
			for _, pkg := range packages {
				rel := cacheScopePath(path)
				for _, violation := range cacheScopeViolations(fset, pkg, imp, "kairotrade/"+filepath.ToSlash(rel)) {
					t.Error(violation)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func cacheScopeViolations(fset *token.FileSet, pkg *ast.Package, imp types.Importer, path string) []string {
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	files := []*ast.File{}
	for _, file := range pkg.Files {
		files = append(files, file)
	}
	config := types.Config{Importer: imp}
	if _, err := config.Check(path, fset, files, info); err != nil {
		return []string{fmt.Sprintf("type-check cache guard: %v", err)}
	}
	violations := []string{}
	g := cacheKeyGraph{globals: map[string]ast.Expr{}, defs: map[*ast.Object][]ast.Expr{}, funcs: map[string]*ast.FuncDecl{}, calls: map[string][]*ast.CallExpr{}, params: map[*ast.Object]cacheKeyParam{}, fields: map[string][]ast.Expr{}, trusted: map[*ast.Object]bool{}, types: info}
	structs := map[string][]string{}
	for _, file := range pkg.Files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				g.funcs[fn.Name.Name] = fn
				i := 0
				for _, field := range fn.Type.Params.List {
					for _, name := range field.Names {
						if pkg.Name == "core" && fn.Name.Name == "Remember" && i == 2 {
							g.trusted[name.Obj] = true
						}
						g.params[name.Obj] = cacheKeyParam{fn.Name.Name, i}
						i++
					}
				}
			}
			if gen, ok := decl.(*ast.GenDecl); ok {
				for _, spec := range gen.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok {
						for i, name := range v.Names {
							if i < len(v.Values) {
								g.globals[name.Name] = v.Values[i]
							}
						}
					}
					if v, ok := spec.(*ast.TypeSpec); ok {
						if st, ok := v.Type.(*ast.StructType); ok {
							for _, f := range st.Fields.List {
								for _, name := range f.Names {
									structs[v.Name.Name] = append(structs[v.Name.Name], name.Name)
								}
							}
						}
					}
				}
			}
		}
	}
	for _, file := range pkg.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch v := node.(type) {
			case *ast.AssignStmt:
				if len(v.Rhs) == 1 && len(v.Lhs) > 1 && g.privateKeyCall(v.Rhs[0]) && cacheCallName(v.Lhs[1]) == "_" {
					violations = append(violations, fmt.Sprintf("discarded PrivateKey error at %s", fset.Position(v.Pos())))
				}
				if v.Tok == token.ADD_ASSIGN {
					break
				}
				for i, left := range v.Lhs {
					if name, ok := left.(*ast.Ident); ok && name.Obj != nil && i < len(v.Rhs) {
						g.defs[name.Obj] = append(g.defs[name.Obj], v.Rhs[i])
					}
				}
			case *ast.ValueSpec:
				if len(v.Values) == 1 && len(v.Names) > 1 && g.privateKeyCall(v.Values[0]) && v.Names[1].Name == "_" {
					violations = append(violations, fmt.Sprintf("discarded PrivateKey error at %s", fset.Position(v.Pos())))
				}
				for i, name := range v.Names {
					if i < len(v.Values) {
						g.defs[name.Obj] = append(g.defs[name.Obj], v.Values[i])
					}
				}
			case *ast.CallExpr:
				g.calls[cacheCallName(v.Fun)] = append(g.calls[cacheCallName(v.Fun)], v)
			case *ast.CompositeLit:
				for i, elt := range v.Elts {
					if pair, ok := elt.(*ast.KeyValueExpr); ok {
						if name, ok := pair.Key.(*ast.Ident); ok {
							g.fields[name.Name] = append(g.fields[name.Name], pair.Value)
						}
					} else if names := structs[cacheCallName(v.Type)]; i < len(names) {
						g.fields[names[i]] = append(g.fields[names[i]], elt)
					}
				}
			}
			return true
		})
	}
	for _, file := range pkg.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			key := -1
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Redis" && g.cacheReceiver(sel.X) {
				path := cacheScopePath(fset.Position(call.Pos()).Filename)
				switch path {
				case "internal/core/cache_stats.go":
				default:
					violations = append(violations, fmt.Sprintf("Cache.Redis outside allowlist at %s", fset.Position(call.Pos())))
				}
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && len(call.Args) > 1 {
				switch sel.Sel.Name {
				case "Get", "Set", "SetShared", "Delete", "Acquire", "Release":
					if g.cacheReceiver(sel.X) {
						key = 1
					}
				}
			}
			if cacheCallName(call.Fun) == "Remember" && len(call.Args) > 2 {
				key = 2
			}
			if key >= 0 && !g.scoped(call.Args[key], map[ast.Expr]bool{}) {
				violations = append(violations, fmt.Sprintf("cache/store key has no allowed scope at %s", fset.Position(call.Args[key].Pos())))
			}
			return true
		})
	}
	return violations
}

func (g cacheKeyGraph) cacheReceiver(e ast.Expr) bool {
	typ := g.types.TypeOf(e)
	if typ == nil {
		return false
	}
	typ = types.Unalias(typ)
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = types.Unalias(ptr.Elem())
	}
	named, ok := typ.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	obj := named.Obj()
	return obj.Name() == "Cache" && obj.Pkg().Path() == "kairotrade/internal/core" || obj.Name() == "SnapshotStore" && obj.Pkg().Path() == "kairotrade/internal/market"
}

func (g cacheKeyGraph) privateKeyCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	var name *ast.Ident
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		name = fun.Sel
	case *ast.Ident:
		name = fun
	}
	if name == nil {
		return false
	}
	obj := g.types.Uses[name]
	return obj != nil && obj.Name() == "PrivateKey" && obj.Pkg() != nil && obj.Pkg().Path() == "kairotrade/internal/core"
}

func (g cacheKeyGraph) scoped(e ast.Expr, seen map[ast.Expr]bool) bool {
	if seen[e] {
		return true
	}
	seen[e] = true
	all := func(values []ast.Expr) bool {
		if len(values) == 0 {
			return false
		}
		for _, value := range values {
			if !g.scoped(value, seen) {
				return false
			}
		}
		return true
	}
	switch v := e.(type) {
	case *ast.BasicLit:
		s, err := strconv.Unquote(v.Value)
		if err != nil {
			return false
		}
		for _, prefix := range cacheKeyPrefixes {
			if s == prefix || strings.HasSuffix(prefix, ":") && strings.HasPrefix(s, prefix) {
				return true
			}
		}
	case *ast.BinaryExpr:
		if literal, ok := v.X.(*ast.BasicLit); ok {
			if literal.Value == `"data:"` || literal.Value == `"error:"` || literal.Value == `"load:"` || literal.Value == `"lock:"` {
				return g.scoped(v.Y, seen)
			}
		}
		return g.scoped(v.X, seen)
	case *ast.ParenExpr:
		return g.scoped(v.X, seen)
	case *ast.Ident:
		if g.trusted[v.Obj] {
			return true
		}
		if values := g.defs[v.Obj]; len(values) > 0 {
			return all(values)
		}
		if param, ok := g.params[v.Obj]; ok {
			values := []ast.Expr{}
			for _, call := range g.calls[param.name] {
				if param.index < len(call.Args) {
					values = append(values, call.Args[param.index])
				}
			}
			return all(values)
		}
		if value := g.globals[v.Name]; value != nil {
			return g.scoped(value, seen)
		}

	case *ast.SelectorExpr:
		return all(g.fields[v.Sel.Name])
	case *ast.CallExpr:
		name := cacheCallName(v.Fun)
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "core" && pkg.Obj == nil && (name == "PublicKey" || name == "PrivateKey") {
				return true
			}
		}
		if name == "Sprintf" && len(v.Args) > 0 {
			return g.scoped(v.Args[0], seen)
		}
		if fn := g.funcs[name]; fn != nil {
			values := []ast.Expr{}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if ret, ok := node.(*ast.ReturnStmt); ok && len(ret.Results) > 0 {
					values = append(values, ret.Results[0])
				}
				return true
			})
			return all(values)
		}
	}
	return false
}
