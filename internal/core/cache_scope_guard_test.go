package core

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestCacheScopeGuardRejectsKnownBypasses(t *testing.T) {
	imp := cacheScopeImporter(t)
	cases := []struct {
		name, imports, code, file string
		want                      string
	}{
		{name: "discarded private error", code: `func probe(ctx context.Context, cache *core.Cache) { key, _ := core.PrivateKey("", "notes", "one"); cache.SetShared(ctx, key, true, time.Minute) }`, want: "discarded PrivateKey error"},
		{name: "discarded private declaration", code: `func probe(ctx context.Context, cache *core.Cache) { var key, _ = core.PrivateKey("", "notes", "one"); cache.Set(ctx, key, true, time.Minute) }`, want: "discarded PrivateKey error"},
		{name: "manual private email", code: `func probe(ctx context.Context, cache *core.Cache, email string) { cache.Set(ctx, "private:notes:"+email, true, time.Minute) }`, want: "no allowed scope"},
		{name: "other options version", code: `func probe(ctx context.Context, cache *core.Cache, email string) { cache.Set(ctx, "private:options:v10:"+email, true, time.Minute) }`, want: "no allowed scope"},
		{name: "cache field", code: `type holder struct { stash *core.Cache }; func probe(ctx context.Context, h holder, email string) { h.stash.Set(ctx, email, true, time.Minute) }`, want: "no allowed scope"},
		{name: "store field", imports: `"kairotrade/internal/market"`, code: `type holder struct { snapshots market.SnapshotStore }; func probe(ctx context.Context, h holder, email string) { h.snapshots.Set(ctx, email, true, time.Minute) }`, want: "no allowed scope"},
		{name: "cache alias", code: `type storage = core.Cache; type holder struct { stash *storage }; func probe(ctx context.Context, h holder, email string) { h.stash.Set(ctx, email, true, time.Minute) }`, want: "no allowed scope"},
		{name: "redis escape", code: `func probe(ctx context.Context, cache *core.Cache, email string) { cache.Redis().Set(ctx, email, true, time.Minute) }`, want: "Cache.Redis outside allowlist"},
		{name: "parameter shadows global", code: `var key = "public:ok"; func write(ctx context.Context, cache *core.Cache, key string) { cache.Set(ctx, key, true, time.Minute) }; func probe(ctx context.Context, cache *core.Cache, email string) { write(ctx, cache, email) }`, want: "no allowed scope"},
		{name: "checked private helper", code: `func probe(ctx context.Context, cache *core.Cache) { key, err := core.PrivateKey("owner", "notes", "one"); if err != nil { return }; cache.Set(ctx, key, true, time.Minute) }`},
		{name: "options v1", code: `func probe(ctx context.Context, cache *core.Cache) { key := "private:options:v1:owner"; key += ":NVDA"; cache.Set(ctx, key, true, time.Minute) }`},
		{name: "public helper", code: `func probe(ctx context.Context, cache *core.Cache) { cache.Set(ctx, core.PublicKey("quote", "NVDA"), true, time.Minute) }`},
		{name: "removed team redis escape", file: "../../internal/ai/team_store.go", code: `func probe(ctx context.Context, cache *core.Cache) { cache.Redis().Set(ctx, "owner-hashed-key", true, time.Minute) }`, want: "Cache.Redis outside allowlist"},
		{name: "stats redis allowlist", file: "../../internal/core/cache_stats.go", code: `func probe(ctx context.Context, cache *core.Cache) { cache.Redis().Set(ctx, "probe", true, time.Minute) }`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			filename := tc.file
			if filename == "" {
				filename = "../../internal/ai/cache_scope_probe.go"
			}
			source := "package probe\nimport (\"context\"; \"time\"; \"kairotrade/internal/core\";" + tc.imports + ")\nvar _ *core.Cache\n" + tc.code
			file, err := parser.ParseFile(fset, filename, source, 0)
			if err != nil {
				t.Fatal(err)
			}
			violations := cacheScopeViolations(fset, &ast.Package{Name: "probe", Files: map[string]*ast.File{filename: file}}, imp, "kairotrade/internal/probe")
			if tc.want == "" {
				if len(violations) != 0 {
					t.Fatal(violations)
				}
				return
			}
			if len(violations) != 1 || !strings.Contains(violations[0], tc.want) {
				t.Fatalf("violations = %v, want one %q", violations, tc.want)
			}
		})
	}
}
