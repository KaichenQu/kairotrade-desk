package core

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode"
)

const coreImport = "kairotrade/internal/core"

// Named declarations contain parser tables, old wire/disk values, or model-only instructions.
var copyExemptions = map[string]string{
	"internal/accounts/canonical_notes.go":  "longToken shortToken winToken takeProfitToken lossToken stopLossToken breakEvenToken holdingToken activeToken tickerField directionField entryField stopField targetField riskRewardField outcomeField confidenceField botField analysisField",
	"internal/accounts/note_maintenance.go": "legacyQuantDir",
	"internal/accounts/sentiment.go":        "sentimentSystem",
	"internal/ai/research_symbol.go":        "symbolNames commodityContext goldAlias crudeAlias",
	"internal/market/calendar.go":           "legacyCoverageSuffix",
	"internal/market/calendar_official.go":  "cpiName pceName gdpName",
	"internal/market/macro_tone.go":         "macroToneSystem",
	"internal/market/news_data.go":          "chineseMagnitudeRE currencySuffixRE percentRE percentPrefix quantityPowers quantityCurrencies",
	"internal/market/quiver.go":             "legacyYesterdayPeriod legacyNeutralYesterdayPeriod legacyESTSuffix",
	"internal/market/translation.go":        "translationSystem",
	"internal/scan/comments.go":             "privateModelName",
}

// These files implement Chinese tokenization and validation for scan inputs.
var copyParserFiles = map[string]bool{
	"internal/scan/text_guard_words.go":  true,
	"internal/scan/text_number_words.go": true,
	"internal/scan/text_numbers.go":      true,
}

// These functions write or match canonical storage values, or explicitly produce both languages.
var fixedChineseCopy = map[string]string{
	"internal/accounts/canonical_notes.go": "validateNote",
	"internal/localmodel/signin.go":        "signInRequestFailure",
	"internal/market/calendar.go":          "calendarName",
	"internal/market/data_sources.go":      "dataSourceRows",
	"internal/market/official_data.go":     "normalizeMacro",
	"internal/market/translation.go":       "translate",
	"internal/scan/risk_flags.go":          "riskFlagLabels currentRiskFlags",
	"internal/strategy/import.go":          "importDefinition",
	"internal/strategy/importer/import.go": "invalid unsupported decodeAnswer",
}

func TestUserCopyIsBilingual(t *testing.T) {
	root := filepath.Join("..", "..")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "list", "-export", "-deps", "-json", "./internal/...", "./cmd/...")
	cmd.Dir = root
	raw, err := cmd.Output()
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			t.Fatalf("list packages: %v\n%s", err, failure.Stderr)
		}
		t.Fatal(err)
	}
	type goPackage struct {
		Dir, ImportPath, Export string
		GoFiles                 []string
		DepOnly                 bool
	}
	var packages []goPackage
	exports := map[string]string{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	for decoder.More() {
		var pkg goPackage
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatal(err)
		}
		exports[pkg.ImportPath] = pkg.Export
		if !pkg.DepOnly {
			packages = append(packages, pkg)
		}
	}
	set := token.NewFileSet()
	conf := types.Config{Importer: importer.ForCompiler(set, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range packages {
		files := make([]*ast.File, 0, len(pkg.GoFiles))
		for _, name := range pkg.GoFiles {
			path := filepath.Join(pkg.Dir, name)
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, file)
		}
		info := copyTypeInfo(t, conf, set, pkg.ImportPath, files)
		for _, file := range files {
			rel, err := filepath.Rel(absRoot, set.Position(file.Pos()).Filename)
			if err != nil {
				t.Fatal(err)
			}
			for _, issue := range userCopyIssues(file, filepath.ToSlash(rel), info) {
				t.Errorf("%s: %s", set.Position(issue.pos), issue.message)
			}
		}
	}
	testPlantedCopyViolations(t, conf)
}

func copyTypeInfo(t *testing.T, conf types.Config, set *token.FileSet, path string, files []*ast.File) *types.Info {
	t.Helper()
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	if _, err := conf.Check(path, set, files, info); err != nil {
		t.Fatal(err)
	}
	return info
}

type copyIssue struct {
	pos     token.Pos
	message string
}

func userCopyIssues(file *ast.File, path string, info *types.Info) []copyIssue {
	aliases := map[types.Object]ast.Expr{}
	ast.Inspect(file, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if ok && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 {
			if name, ok := assign.Lhs[0].(*ast.Ident); ok {
				if obj := info.Defs[name]; obj != nil {
					aliases[obj] = assign.Rhs[0]
				} else {
					delete(aliases, info.Uses[name])
				}
			}
		}
		return true
	})

	translated := map[*ast.BasicLit]bool{}
	var issues []copyIssue
	ast.PreorderStack(file, nil, func(node ast.Node, parents []ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		fun := ast.Unparen(call.Fun)
		if id, ok := fun.(*ast.Ident); ok && aliases[info.Uses[id]] != nil {
			fun = ast.Unparen(aliases[info.Uses[id]])
		}
		zh, en, lang := localizedCall(fun, call.Args, info)
		if stringConstant(lang, info) == string(Chinese) {
			allowed := false
			for _, parent := range parents {
				if fn, ok := parent.(*ast.FuncDecl); ok {
					allowed = namedCopyException(fixedChineseCopy[path], fn.Name.Name)
					break
				}
			}
			if !allowed {
				issues = append(issues, copyIssue{call.Pos(), "select copy using the request language"})
			}
		}
		if literal, ok := zh.(*ast.BasicLit); ok {
			english := strings.TrimSpace(stringConstant(en, info))
			if english != "" && !containsHan(english) {
				translated[literal] = true
			}
		}
		return true
	})

	ast.PreorderStack(file, nil, func(node ast.Node, parents []ast.Node) bool {
		literal, ok := node.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING || translated[literal] || copyParserFiles[path] {
			return true
		}
		value := stringConstant(literal, info)
		if !containsHan(value) {
			return true
		}
		for _, parent := range parents {
			if decl, ok := parent.(*ast.ValueSpec); ok {
				for i, expr := range decl.Values {
					if literal.Pos() >= expr.Pos() && literal.End() <= expr.End() && i < len(decl.Names) &&
						namedCopyException(copyExemptions[path], decl.Names[i].Name) {
						return true
					}
				}
			}
		}
		issues = append(issues, copyIssue{literal.Pos(), "pair Chinese copy with nonempty English copy: " + value})
		return true
	})
	return issues
}

func namedCopyException(names, name string) bool {
	return strings.Contains(" "+names+" ", " "+name+" ")
}

func containsHan(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

func stringConstant(expr ast.Expr, info *types.Info) string {
	if value := info.Types[expr].Value; value != nil && value.Kind() == constant.String {
		return constant.StringVal(value)
	}
	return ""
}

func localizedCall(fun ast.Expr, args []ast.Expr, info *types.Info) (zh, en, lang ast.Expr) {
	var object types.Object
	var selector *ast.SelectorExpr
	switch ref := fun.(type) {
	case *ast.Ident:
		object = info.Uses[ref]
	case *ast.SelectorExpr:
		selector = ref
		object = info.Uses[ref.Sel]
	}
	fn, ok := object.(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != coreImport {
		return nil, nil, nil
	}
	signature := fn.Type().(*types.Signature)
	if signature.Recv() == nil && fn.Name() == "Copy" && len(args) == 2 {
		return ast.Unparen(args[0]), ast.Unparen(args[1]), nil
	}
	if selector == nil || signature.Recv() == nil || fn.Name() != "Text" {
		return nil, nil, nil
	}
	receiver, ok := types.Unalias(signature.Recv().Type()).(*types.Named)
	if !ok || receiver.Obj().Pkg().Path() != coreImport {
		return nil, nil, nil
	}
	binding := selector.X
	if selection := info.Selections[selector]; selection != nil && selection.Kind() == types.MethodExpr {
		binding, args = args[0], args[1:]
	}
	switch receiver.Obj().Name() {
	case "Language":
		if len(args) == 2 {
			return ast.Unparen(args[0]), ast.Unparen(args[1]), binding
		}
	case "Bilingual":
		if len(args) == 1 {
			return nil, nil, args[0]
		}
	}
	return nil, nil, nil
}

func testPlantedCopyViolations(t *testing.T, conf types.Config) {
	for _, tc := range []struct {
		name, path, code string
		wantIssues       int
	}{
		{"empty English", "fixture.go", `func f() string { return core.Copy("纯中文空英文", "").Text(core.English) }`, 1},
		{"blank English", "fixture.go", `func f() string { return core.Copy("纯中文空英文", " ").Text(core.English) }`, 1},
		{"dynamic English", "fixture.go", `func f(en string) string { return core.Copy("纯中文", en).Text(core.English) }`, 1},
		{"forced Chinese language receiver", "fixture.go", `func f() string { return core.Chinese.Text("强制返回中文", "ignored") }`, 1},
		{"forced Chinese bilingual argument", "fixture.go", `func f() string { return core.Copy("联储主席讲话", "Fed chair speaks").Text(core.Chinese) }`, 1},
		{"forced Chinese alias", "fixture.go", `func f() string { text := core.Chinese.Text; return text("只返回中文", "Ignored") }`, 1},
		{"lookalike method", "fixture.go", `type fakeText struct{}; func (fakeText) Text(zh string, n int) string { return zh }; func f() string { return (fakeText{}).Text("伪造方法纯中文", 0) }`, 1},
		{"lookalike copy", "fixture.go", `func Copy(zh, en string) string { return zh }; func f() string { return Copy("伪造函数纯中文", "Ignored") }`, 1},
		{"formerly exempt prompt", "internal/ai/research_prompt.go", `func researchPrompt() string { return "提示词中的中文泄漏" }`, 1},
		{"formerly exempt parser", "internal/accounts/canonical_notes.go", `func direction() string { const longToken = "多"; return longToken + "未登记文案" }`, 1},
		{"request-language method alias", "fixture.go", `func f(lang core.Language) string { text := lang.Text; return text("输入消息。", "Enter a message.") }`, 0},
	} {
		t.Run("planted/"+tc.name, func(t *testing.T) {
			set := token.NewFileSet()
			src := "package fixture\nimport core \"" + coreImport + "\"\nvar _ = core.English\n" + tc.code
			file, err := parser.ParseFile(set, tc.path, src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			info := copyTypeInfo(t, conf, set, "kairotrade/internal/fixture", []*ast.File{file})
			if issues := userCopyIssues(file, tc.path, info); len(issues) != tc.wantIssues {
				t.Fatalf("got %v, want %d issues", issues, tc.wantIssues)
			}
		})
	}
}
