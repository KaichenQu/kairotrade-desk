package strategy

import (
	"context"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestBuiltinAttributionComplete(t *testing.T) {
	source := CoreV2().Source
	if !strings.HasPrefix(source.URL, "https://") {
		t.Fatal("builtin source URL must be HTTPS")
	}
	for name, value := range map[string]string{"url": source.URL, "commit": source.Commit, "path": source.Path, "author": source.Author, "license": source.License, "copyright": source.Copyright} {
		if strings.TrimSpace(value) == "" {
			t.Fatal("missing builtin attribution", name)
		}
	}
}

func TestImportReservesBuiltinLibrary(t *testing.T) {
	for _, slug := range append(builtinSlugs(), "scan") {
		if !reservedImportSlug(slug) {
			t.Fatal("unreserved builtin", slug)
		}
		s, store, _ := importFixture(t)
		s.SetImporter(func(context.Context, string) (ImportResult, error) {
			d := simple()
			d.Name = slug
			return ImportResult{Definition: d}, nil
		})
		status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
		if status != 200 || store.rows[len(store.rows)-1].Slug != slug+"-2" {
			t.Fatal(slug, status, out)
		}
	}
}
