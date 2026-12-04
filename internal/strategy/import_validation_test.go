package strategy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestImportSourceControlsAndURLNormalization(t *testing.T) {
	for _, field := range []string{"author", "commit", "path", "license", "url"} {
		for _, control := range []rune{0, '\t', '\n', 0x1f, 0x7f} {
			t.Run(fmt.Sprintf("%s_%d", field, control), func(t *testing.T) {
				s, _, calls := importFixture(t)
				status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(`strategy("x")`, map[string]string{field: "a" + string(control) + "b"}), core.User{ID: "owner"})
				if status != 400 || out["code"] != "INVALID_STRATEGY_IMPORT" || *calls != 0 {
					t.Fatal(status, out, *calls)
				}
			})
		}
	}
	for _, tc := range []struct{ raw, want string }{
		{" https://x.example/ a ", "https://x.example/%20a"},
		{"https://x.example/中", "https://x.example/%E4%B8%AD"},
		{"https://[::1]/", "https://[::1]/"},
		{"https://x.example/a%2fb", "https://x.example/a%2fb"},
		{"https://evil.example#javascript:alert(1)", "https://evil.example#javascript:alert(1)"},
	} {
		s, store, _ := importFixture(t)
		status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(`strategy("x")`, map[string]string{"url": tc.raw, "author": "\t Owner\n"}), core.User{ID: "owner"})
		if status != 200 || store.rows[len(store.rows)-1].Definition.Source.URL != tc.want || store.rows[len(store.rows)-1].Definition.Source.Author != "Owner" {
			t.Fatal(tc, status, out)
		}
	}
}

func TestImportedNameBounds(t *testing.T) {
	for _, name := range []string{"a\x00b", strings.Repeat("中", 5000), strings.Repeat("x", 201), strings.Repeat("中", 200)} {
		s, store, _ := importFixture(t)
		s.SetImporter(func(context.Context, string) (ImportResult, error) {
			d := simple()
			d.Name = name
			return ImportResult{Definition: d}, nil
		})
		status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
		if name == strings.Repeat("中", 200) {
			if status != 200 {
				t.Fatal(status, out)
			}
			continue
		}
		want := `{"code":"invalid_definition","errors":[{"en":"The strategy definition is invalid.","zh":"策略定义无效。"}]}`
		raw, _ := json.Marshal(out)
		if status != 422 || string(raw) != want || len(store.rows) != 1 {
			t.Fatal(status, out)
		}
	}
}

func TestImportStoredURLLimit(t *testing.T) {
	for _, suffix := range []string{strings.Repeat("中", 94), strings.Repeat("x", 282)} {
		url := "https://x.example/" + suffix
		if len(url) != 300 {
			t.Fatal("fixture must hit the input boundary", len(url))
		}
		s, store, calls := importFixture(t)
		status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(`strategy("Test")`, map[string]string{"url": url}), core.User{ID: "owner"})
		if strings.Contains(url, "中") {
			if status != 400 || out["code"] != "INVALID_STRATEGY_IMPORT" || *calls != 0 || len(store.rows) != 1 {
				t.Fatal(status, out, *calls)
			}
		} else if status != 200 || len(store.rows[1].Definition.Source.URL) != 300 {
			t.Fatal(status, out)
		}
	}
}
