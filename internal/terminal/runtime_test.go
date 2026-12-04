package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixtureResponse(text string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text))}
}

func TestStandaloneCLIUsesEmbeddedKnowledgeAndPersonalAPIWithoutSiteKey(t *testing.T) {
	t.Setenv("KAIRO_API_KEY", "fixture-personal-key")
	for _, research := range []bool{false, true} {
		t.Run(fmt.Sprint(research), func(t *testing.T) {
			store, config, err := OpenStore(t.TempDir(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			config.Provider, config.BaseURL, config.Model = "byok", "https://api.deepseek.com", "deepseek-flash"
			calls := 0
			upstream := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != "https://api.deepseek.com/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-personal-key" {
					t.Fatal("unexpected destination or key", r.URL)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				messages := core.Array(body["messages"])
				if len(messages) < 2 {
					t.Fatal("missing system or user context")
				}
				if !research && !strings.Contains(core.String(core.Object(messages[0])["content"]), "Canonical Rulebook") {
					t.Fatal("standalone binary lost embedded knowledge")
				}
				return fixtureResponse("data: {\"choices\":[{\"delta\":{\"content\":\"fixture answer\"}}]}\n\ndata: [DONE]\n\n"), nil
			})}
			runtime, err := startRuntime(context.Background(), store, config, upstream)
			if err != nil {
				t.Fatal(err)
			}
			defer runtime.Close()
			var out, errOut bytes.Buffer
			w := &workspace{store: store, config: config, runtime: runtime, out: &out, errOut: &errOut, json: true}
			if err := w.newSession(); err != nil {
				t.Fatal(err)
			}
			if err := w.ask(context.Background(), "研究问题", "", research); err != nil {
				t.Fatal(err, errOut.String())
			}
			if calls != 1 || strings.Contains(out.String(), "fixture-personal-key") || strings.Contains(errOut.String(), "fixture-personal-key") {
				t.Fatal("wrong request count or key leaked", calls)
			}
			var result map[string]any
			if json.Unmarshal(out.Bytes(), &result) != nil || result["answer"] != "fixture answer" || result["complete"] != true {
				t.Fatal(out.String())
			}
			sessions, err := store.Sessions()
			if err != nil || len(sessions) != 1 || len(sessions[0].Messages) != 2 {
				t.Fatal("completed round not persisted", sessions, err)
			}
		})
	}
}

func TestFailedAndCancelledCLIRoundsNeverPersistOrFallBack(t *testing.T) {
	t.Setenv("KAIRO_API_KEY", "fixture-key")
	for _, scenario := range []string{"partial", "rejected", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			store, config, err := OpenStore(t.TempDir(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			config.Provider, config.BaseURL, config.Model = "byok", "https://api.deepseek.com", "deepseek-flash"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			upstream := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				if scenario == "cancelled" {
					cancel()
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				if scenario == "rejected" {
					return &http.Response{StatusCode: 401, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("private fixture-key"))}, nil
				}
				return fixtureResponse("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"), nil
			})}
			runtime, err := startRuntime(context.Background(), store, config, upstream)
			if err != nil {
				t.Fatal(err)
			}
			defer runtime.Close()
			var out bytes.Buffer
			w := &workspace{store: store, config: config, runtime: runtime, out: &out, errOut: &out}
			if err := w.newSession(); err != nil {
				t.Fatal(err)
			}
			err = w.ask(ctx, "question", "", false)
			if err == nil || calls.Load() != 1 || len(w.session.Messages) != 0 || strings.Contains(err.Error(), "fixture-key") {
				t.Fatal(err, calls.Load(), w.session)
			}
			sessions, err := store.Sessions()
			if err != nil || len(sessions) != 0 {
				t.Fatal("failed round persisted", err, sessions)
			}
		})
	}
}

func TestCallbackIsOnlyPublicRuntimeRouteAndOwnerCannotBeSpoofed(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		core.JSON(w, 200, map[string]any{"owner": core.UserFrom(r.Context()).ID})
	})
	handler := runtimeHandler(api, "cli-fixture-owner", "fixture-capability", "127.0.0.1:33333")
	for _, tc := range []struct {
		path, token, host, remote string
		status                    int
	}{
		{"/api/chat", "", "127.0.0.1:33333", "127.0.0.1:50001", 403},
		{"/api/chat", "wrong", "127.0.0.1:33333", "127.0.0.1:50001", 403},
		{"/api/chat", "fixture-capability", "attacker.invalid", "127.0.0.1:50001", 403},
		{"/api/chat", "fixture-capability", "127.0.0.1:33333", "192.0.2.1:50001", 403},
		{"/api/credits", "fixture-capability", "127.0.0.1:33333", "127.0.0.1:50001", 404},
		{"/api/local-model/callback", "", "127.0.0.1:33333", "127.0.0.1:50001", 200},
		{"/api/chat", "fixture-capability", "127.0.0.1:33333", "127.0.0.1:50001", 200},
	} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:33333"+tc.path, nil)
		r.Host, r.RemoteAddr = tc.host, tc.remote
		if tc.token != "" {
			r.Header.Set("Authorization", "Bearer "+tc.token)
		}
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "untrusted-owner"}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(tc, w.Code)
		}
		if tc.path == "/api/chat" && w.Code == 200 && !strings.Contains(w.Body.String(), "cli-fixture-owner") {
			t.Fatal("caller spoofed local profile")
		}
	}
}

func TestPrivateProfileLockResumeAndSecretFreeConfiguration(t *testing.T) {
	t.Setenv("KAIRO_API_KEY", "fixture-never-save-api-key")
	root := t.TempDir()
	a, config, err := OpenStore(root, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, _, err := OpenStore(root, "alpha"); err == nil {
		t.Fatal("concurrent profile use was allowed")
	}
	b, other, err := OpenStore(root, "beta")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if config.Owner == other.Owner {
		t.Fatal("profiles shared an owner")
	}
	id, _ := opaqueID()
	if err := a.SaveSession(Session{ID: id, Messages: []Message{{"user", "private alpha question"}, {"assistant", "answer"}}}); err != nil {
		t.Fatal(err)
	}
	if sessions, err := b.Sessions(); err != nil || len(sessions) != 0 {
		t.Fatal("session crossed profiles", sessions, err)
	}
	w := &workspace{store: a}
	if err := w.resume("last"); err != nil || w.session.ID != id {
		t.Fatal(err, w.session)
	}
	for _, name := range []string{"config.json", filepath.Join("sessions", id+".json")} {
		info, err := os.Stat(filepath.Join(a.Root, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("unsafe private file", info, err)
		}
		data, err := os.ReadFile(filepath.Join(a.Root, name))
		if err != nil || bytes.Contains(data, []byte("fixture-never-save-api-key")) {
			t.Fatal("personal API key entered persistence", err)
		}
	}
	a.Close()
	again, saved, err := OpenStore(root, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if saved.Owner != config.Owner {
		t.Fatal("profile identity changed on restart")
	}
}

func TestStoreRejectsInsecureParentDirectoriesBeforeCreatingProfile(t *testing.T) {
	for _, kind := range []string{"public-root", "public-profiles", "symlink-root", "symlink-profiles"} {
		t.Run(kind, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "config")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			path := root
			if strings.HasSuffix(kind, "profiles") {
				path = filepath.Join(root, "profiles")
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(kind, "symlink") {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(t.TempDir(), path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Chmod(path, 0777); err != nil {
				t.Fatal(err)
			}
			store, _, err := OpenStore(root, "fixture")
			if err == nil {
				store.Close()
				t.Fatal("unsafe parent allowed private profile storage")
			}
			if _, err := os.Lstat(filepath.Join(root, "profiles", "fixture")); !os.IsNotExist(err) {
				t.Fatal("profile was created through an unsafe parent", err)
			}
		})
	}
}

func TestReadStreamRequiresCompletionAndStripsTerminalControls(t *testing.T) {
	for _, tc := range []struct {
		stream            string
		research, success bool
	}{
		{"data: {\"text\":\"answer\"}\n\ndata: [DONE]\n\n", false, true},
		{"data: {\"text\":\"answer\"}\n\ndata: [DONE]\n\n", true, false},
		{"data: {\"text\":\"answer\"}\n\ndata: {\"phase\":\"complete\"}\n\ndata: [DONE]\n\n", true, true},
		{"data: {\"text\":\"partial\"}\n\n", false, false},
		{"data: {\"error\":\"rejected\"}\n\ndata: [DONE]\n\n", false, false},
	} {
		_, err := readStream(context.Background(), strings.NewReader(tc.stream), tc.research, nil)
		if (err == nil) != tc.success {
			t.Fatal(tc, err)
		}
	}
	if got := safeText("normal\x1b]52;c;secret\a\r\b\u009b\nnext"); strings.ContainsAny(got, "\x1b\a\r\b\u009b") || !strings.Contains(got, "\nnext") {
		t.Fatal("terminal control escaped filtering")
	}
}

func TestCommandOptionsAfterSubcommandAndProfilePermissionRejection(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"status", "--json", "--config-dir", root, "--profile", "after-command"}, strings.NewReader(""), &out, &out, "fixture"); err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	if json.Unmarshal(out.Bytes(), &status) != nil || status["chatgptConnected"] != false || status["provider"] != "codex" {
		t.Fatal(out.String())
	}
	profile := filepath.Join(root, "profiles", "after-command")
	if err := os.Chmod(filepath.Join(profile, "config.json"), 0644); err != nil {
		t.Fatal(err)
	}
	if store, _, err := OpenStore(root, "after-command"); err == nil {
		store.Close()
		t.Fatal("publicly readable configuration accepted")
	}
}

func TestNoKeyNeverStartsInferenceAndModelSwitchStartsFreshSession(t *testing.T) {
	t.Setenv("KAIRO_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "fixture-openai-key")
	store, config, err := OpenStore(t.TempDir(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var out bytes.Buffer
	w := &workspace{store: store, config: config, out: &out, errOut: &out}
	if err := w.newSession(); err != nil {
		t.Fatal(err)
	}
	w.session.Messages = []Message{{"user", "private previous context"}, {"assistant", "answer"}}
	id := w.session.ID
	if err := w.command(context.Background(), "/model qwen fixture-model"); err != nil {
		t.Fatal(err)
	}
	if len(w.session.Messages) != 0 || w.session.ID == id || w.config.Model != "fixture-model" {
		t.Fatal("model switch retained another provider's context")
	}
	if _, err := w.apiSettings(); err == nil {
		t.Fatal("Qwen reused another provider's key")
	}
	if err := w.ask(context.Background(), "question", "", false); err == nil {
		t.Fatal("missing personal key used an inference runtime")
	}
}

func TestHelpAndVersionCreateNoProfileOrNetwork(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Fatal("null input was mistaken for an interactive terminal")
	}
	for _, args := range [][]string{{"--help"}, {"--version"}, {"models"}} {
		var out bytes.Buffer
		if err := Run(context.Background(), args, strings.NewReader(""), &out, &out, "fixture-version"); err != nil || out.Len() == 0 {
			t.Fatal(args, err, out.String())
		}
	}
	for _, args := range [][]string{{"agents"}, {"--agent", "risk"}, {"--focus", "legacy focus"}} {
		var out bytes.Buffer
		if err := Run(context.Background(), args, strings.NewReader(""), &out, &out, "fixture-version"); err == nil || out.Len() != 0 {
			t.Fatal("retired CLI entry accepted", args, err, out.String())
		}
	}
	var jsonOutput, diagnostics bytes.Buffer
	if err := Run(context.Background(), []string{"--json", "--not-supported"}, strings.NewReader(""), &jsonOutput, &diagnostics, "fixture"); err == nil || jsonOutput.Len() != 0 {
		t.Fatal("invalid JSON invocation wrote non-JSON stdout")
	}
	for _, invalid := range []string{"../escape", "", "bad/name"} {
		if _, _, err := OpenStore(t.TempDir(), invalid); err == nil {
			t.Fatal("invalid profile accepted", invalid)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	lines := inputLines(ctx, reader)
	cancel()
	select {
	case <-lines:
		t.Fatal("cancelled reader emitted input")
	case <-time.After(time.Millisecond):
	}
	if _, err := readStream(ctx, strings.NewReader("data: [DONE]\n"), false, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
