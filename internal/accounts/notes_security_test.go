package accounts

import (
	"net/http"
	"strings"
	"testing"
)

func TestDeleteNoteRejectsForeignOrTraversingObjectBeforeWrites(t *testing.T) {
	for _, key := range []string{
		"notes/bob/2026-10-17_NVDA_abcdef.md",
		"notes/alice2/2026-10-17_NVDA_abcdef.md",
		"notes/alice/../bob/secret.md",
		"notes/alice/%2e%2e%2fbob%2fsecret.md",
		"notes/alice/..\\bob\\secret.md",
		"", "notes/alice/",
	} {
		t.Run(key, func(t *testing.T) {
			env := sbEnv()
			for k, v := range map[string]string{"R2_ACCOUNT_ID": "test-account", "R2_ACCESS_KEY_ID": "test-key", "R2_SECRET_ACCESS_KEY": "test-secret"} {
				env[k] = v
			}
			calls := 0
			_, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/trade_notes") || r.URL.Query().Get("user_id") != "eq.alice" {
					t.Fatal("untrusted note index caused an object or index write", r.Method, r.URL.Path)
				}
				return response(200, []any{map[string]any{"r2_key": key}}), nil
			})
			w := invoke(mux, "DELETE", "/api/notes/11111111-1111-1111-1111-111111111111", nil, "", "alice", "")
			if w.Code != 403 || calls != 1 {
				t.Fatal("foreign object boundary not enforced", w.Code, calls)
			}
		})
	}
}

func TestNoteObjectOwnershipPreservesCanonicalAndLegacyFlatNames(t *testing.T) {
	for _, name := range []string{"2026-10-17_NVDA_abcdef.md", "source.md"} {
		if !ownedNoteKey("alice", "notes/alice/"+name) {
			t.Fatal("valid user object rejected", name)
		}
	}
	if ownedNoteKey("alice/../bob", "notes/alice/../bob/source.md") {
		t.Fatal("path-like owner accepted")
	}
}
