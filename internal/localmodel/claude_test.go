package localmodel

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// The child is this test binary, never an installed CLI or live provider.
func TestClaudeSubprocessFixture(t *testing.T) {
	separator := slices.Index(os.Args, "--")
	if separator < 0 || separator+2 >= len(os.Args) {
		return
	}
	scenario, kind := os.Args[separator+1], os.Args[separator+2]
	if kind == "auth" {
		if scenario == "api" {
			fmt.Print(`{"loggedIn":true,"authMethod":"api_key"}`)
		} else if scenario == "otheridentity" {
			fmt.Print(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"other@example.test","orgId":"fixture-org"}`)
		} else {
			fmt.Print(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"owner@example.test","orgId":"fixture-org"}`)
		}
		os.Exit(0)
	}
	_, _ = io.ReadAll(os.Stdin)
	fmt.Println(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"本机订阅回答"}}}`)
	if scenario == "wait" {
		time.Sleep(30 * time.Second)
	}
	if scenario != "partial" {
		fmt.Println(`{"type":"result","subtype":"success","is_error":false}`)
	}
	os.Exit(0)
}

func fixtureClaude(t *testing.T, scenario string, calls *int) commandFactory {
	t.Helper()
	return func(ctx context.Context, args ...string) *exec.Cmd {
		*calls = *calls + 1
		for _, flag := range []string{"--safe-mode", "--restricted", "--strict-mcp-config", "--tools", "--disallowedTools"} {
			if !slices.Contains(args, flag) {
				t.Fatal("isolation flag missing", flag)
			}
		}
		if i := slices.Index(args, "--tools"); i < 0 || args[i+1] != "" {
			t.Fatal("tools enabled")
		}
		kind := "run"
		if slices.Contains(args, "auth") {
			kind = "auth"
		} else {
			i := slices.Index(args, "--system-prompt-file")
			if i < 0 {
				t.Fatal("system prompt exposed in argv")
			}
			info, err := os.Stat(args[i+1])
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("unsafe prompt file", err)
			}
			if !slices.Contains(args, "--no-session-persistence") {
				t.Fatal("transcripts enabled")
			}
		}
		return exec.CommandContext(ctx, os.Args[0], "-test.run=TestClaudeSubprocessFixture", "--", scenario, kind)
	}
}

func TestClaudeConnectionOwnershipAndCompletedStreams(t *testing.T) {
	s := localService(t)
	calls := 0
	s.claudeCommand = fixtureClaude(t, "complete", &calls)
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/connect", "alice"))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/connect", "bob"))
	if w.Code != 409 || calls != 1 {
		t.Fatal("another account claimed subscription", w.Code, calls)
	}
	if s.ClaudeStatus(localRequest("GET", "/api/local-model/claude/status", "bob"))["connected"] != false {
		t.Fatal("status crossed accounts")
	}
	var output strings.Builder
	if err := s.StreamClaude(context.Background(), "bob", "system", []any{map[string]any{"role": "user", "content": "question"}}, func(text string) error { _, e := output.WriteString(text); return e }); err == nil || calls != 1 {
		t.Fatal("another account ran subscription")
	}
	if err := s.StreamClaude(context.Background(), "alice", "system", []any{map[string]any{"role": "user", "content": "question"}}, func(text string) error { _, e := output.WriteString(text); return e }); err != nil || output.String() != "本机订阅回答" {
		t.Fatal(err, output.String())
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/disconnect", "bob"))
	if s.claudeOwner != "alice" {
		t.Fatal("another account disconnected subscription")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/disconnect", "alice"))
	if s.claudeOwner != "" {
		t.Fatal("disconnect failed")
	}
}

func TestClaudeRejectsAPIBillingAndPartialOrCancelledRuns(t *testing.T) {
	for _, scenario := range []string{"api", "partial", "wait"} {
		t.Run(scenario, func(t *testing.T) {
			s := localService(t)
			calls := 0
			s.claudeCommand = fixtureClaude(t, scenario, &calls)
			s.claudeOwner = "alice"
			if scenario != "api" {
				s.claudeIdentity, _ = s.claudeAuthenticated(context.Background())
				calls = 0
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := s.StreamClaude(ctx, "alice", "system", []any{map[string]any{"role": "user", "content": "question"}}, func(string) error {
				if scenario == "wait" {
					cancel()
				}
				return nil
			})
			if err == nil {
				t.Fatal("incomplete or API-backed run succeeded")
			}
			if scenario == "api" && calls != 1 {
				t.Fatal("API billing reached inference", calls)
			}
		})
	}
}

func TestClaudeAccountChangedRequiresExplicitReconnection(t *testing.T) {
	s := localService(t)
	calls := 0
	s.claudeCommand = fixtureClaude(t, "complete", &calls)
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/connect", "alice"))
	if w.Code != 200 || s.claudeIdentity == "" {
		t.Fatal("subscription identity was not bound")
	}
	s.claudeCommand = fixtureClaude(t, "otheridentity", &calls)
	err := s.StreamClaude(context.Background(), "alice", "system", []any{map[string]any{"role": "user", "content": "question"}}, func(string) error {
		t.Fatal("changed CLI identity reached inference")
		return nil
	})
	if err == nil || calls != 2 {
		t.Fatal("changed CLI identity accepted", err, calls)
	}
}

func TestClaudeHostedGateAndCredentialEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "fixture-secret")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "fixture-secret")
	t.Setenv("ANTHROPIC_BASE_URL", "https://untrusted.invalid")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fixture-secret")
	for _, value := range claudeEnvironment() {
		if strings.Contains(value, "fixture-secret") || strings.Contains(value, "untrusted.invalid") {
			t.Fatal("inherited provider credentials")
		}
	}
	s := localService(t)
	s.App.Env["NODE_ENV"] = "production"
	calls := 0
	s.claudeCommand = fixtureClaude(t, "complete", &calls)
	mux := http.NewServeMux()
	s.Register(mux)
	for _, path := range []string{"connect", "disconnect"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/"+path, "alice"))
		if w.Code != 403 || calls != 0 {
			t.Fatal("hosted request started local client", w.Code, calls)
		}
	}
}

func TestPrivateCLIRestorePinsIdentityAcrossRuntimeRestarts(t *testing.T) {
	s := localService(t)
	calls := 0
	s.claudeCommand = fixtureClaude(t, "complete", &calls)
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, localRequest("POST", "/api/local-model/claude/connect", "cli-fixture-owner"))
	identity := s.ClaudeBinding("cli-fixture-owner")
	if w.Code != 200 || identity == "" || s.ClaudeBinding("cli-another-owner") != "" {
		t.Fatal("binding not owner-scoped", w.Code)
	}
	restarted := localService(t)
	if err := restarted.RestoreClaudeBinding("cli-fixture-owner", identity); err != nil {
		t.Fatal(err)
	}
	restarted.claudeCommand = fixtureClaude(t, "otheridentity", &calls)
	err := restarted.StreamClaude(context.Background(), "cli-fixture-owner", "system", []any{map[string]any{"role": "user", "content": "question"}}, func(string) error { t.Fatal("changed CLI identity reached inference"); return nil })
	if err == nil || calls != 2 {
		t.Fatal("CLI identity changed across restart", err, calls)
	}
	for _, owner := range []string{"", "web-account-owner"} {
		if err := localService(t).RestoreClaudeBinding(owner, identity); err == nil {
			t.Fatal("web adapter restored a CLI binding")
		}
	}
	production := localService(t)
	production.App.Env["NODE_ENV"] = "production"
	if err := production.RestoreClaudeBinding("cli-fixture-owner", identity); err == nil {
		t.Fatal("production restored local consent")
	}
}
