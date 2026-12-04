package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
)

// Child invocations run this test binary with the real CLI entry function and a
// scratch HOME. Only the parent fixture's loopback model endpoint is configured.
func TestCLIProcessFixture(t *testing.T) {
	separator := slices.Index(os.Args, "--kairo-fixture")
	if separator < 0 {
		return
	}
	if err := Run(context.Background(), os.Args[separator+1:], os.Stdin, os.Stdout, os.Stderr, "fixture"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func cliProcess(t *testing.T, ctx context.Context, root string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCLIProcessFixture$", "--", "--kairo-fixture", "--config-dir", filepath.Join(root, "config")}, args...)...)
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + root, "PATH=/usr/bin:/bin", "KAIRO_API_KEY=fixture-process-key", "NO_COLOR=1"}
	return cmd
}

func TestCLIProcessWorksOutsideRepositoryAndResumesCompleteRounds(t *testing.T) {
	root := t.TempDir()
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-process-key" {
			t.Error("wrong provider destination or identity")
		}
		var body struct {
			Messages []Message `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid upstream body")
		}
		if count == 2 && (len(body.Messages) != 4 || body.Messages[2].Role != "assistant" || body.Messages[2].Content != "completed answer") {
			t.Error("session context was not restored", body.Messages)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"completed answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	for index, args := range [][]string{
		{"chat", "first question", "--provider", "byok", "--base-url", provider.URL + "/v1", "--model", "fixture-model", "--json"},
		{"--resume", "last", "-p", "second question", "--json"},
		{"--json"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := cliProcess(t, ctx, root, args...)
		if index == 2 {
			cmd.Stdin = strings.NewReader("piped question")
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		cancel()
		if err != nil {
			t.Fatal(err, stderr.String())
		}
		var result map[string]any
		if json.Unmarshal(stdout.Bytes(), &result) != nil || result["complete"] != true || result["answer"] != "completed answer" || strings.Contains(stdout.String(), "fixture-process-key") {
			t.Fatal(stdout.String())
		}
	}
	if calls.Load() != 3 {
		t.Fatal("request was retried or used a different model", calls.Load())
	}
}

func TestCLIProcessInterruptCancelsProviderAndDoesNotSavePartialRound(t *testing.T) {
	root := t.TempDir()
	started, cancelled := make(chan struct{}), make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(cancelled)
	}))
	defer provider.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := cliProcess(t, ctx, root, "-p", "question", "--provider", "byok", "--base-url", provider.URL+"/v1", "--model", "fixture-model", "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	select {
	case <-started:
	case err := <-finished:
		t.Fatal("CLI exited before inference", err, stderr.String())
	case <-ctx.Done():
		t.Fatal("CLI did not reach fixture")
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err == nil || stdout.Len() != 0 {
		t.Fatal("cancelled CLI reported success", err, stdout.String())
	}
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("interrupt did not cancel upstream")
	}
	store, _, err := OpenStore(filepath.Join(root, "config"), "default")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if sessions, err := store.Sessions(); err != nil || len(sessions) != 0 {
		t.Fatal("cancelled reply persisted", sessions, err)
	}
}

func TestCLILoginCompletesOrCancelsWithoutBrowserTokenCopy(t *testing.T) {
	for _, complete := range []bool{true, false} {
		t.Run(fmt.Sprint(complete), func(t *testing.T) {
			store, config, err := OpenStore(t.TempDir(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			var disconnects atomic.Int32
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture-capability" {
					t.Error("missing local capability")
				}
				switch r.URL.Path {
				case "/api/local-model/connect":
					fmt.Fprint(w, `{"authorizationUrl":"https://auth.openai.com/api/accounts/authorize?fixture=1"}`)
				case "/api/local-model/status":
					fmt.Fprintf(w, `{"connected":%t}`, complete)
				case "/api/local-model/cancel":
					disconnects.Add(1)
					fmt.Fprint(w, `{"connected":false}`)
				default:
					t.Error("unexpected login request", r.URL.Path)
				}
			}))
			defer fixture.Close()
			var stdout, stderr bytes.Buffer
			w := &workspace{store: store, config: config, out: &stdout, errOut: &stderr, noBrowser: true, runtime: &Runtime{base: fixture.URL, secret: "fixture-capability", client: fixture.Client()}}
			deadline := 5 * time.Second
			if !complete {
				deadline = 200 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			err = w.login(ctx, "chatgpt")
			if (err == nil) != complete || (complete && disconnects.Load() != 0) || (!complete && disconnects.Load() != 1) {
				t.Fatal(err, disconnects.Load(), stdout.String())
			}
			if !strings.Contains(stderr.String(), "https://auth.openai.com/") {
				t.Fatal("manual authorization link missing")
			}
		})
	}
}

func TestCLILoginReportsCallbackFailureBeforeTimeout(t *testing.T) {
	for _, lang := range []core.Language{core.English, core.Chinese} {
		t.Run(string(lang), func(t *testing.T) {
			store, config, err := OpenStore(t.TempDir(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			var cancelled atomic.Int32
			detail := lang.Text("授权码无效，请重新授权。（HTTP 400）", "The authorization code is invalid. Sign in again. (HTTP 400)")
			const authURL = "https://auth.openai.com/api/accounts/authorize?fixture=1"
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/local-model/connect":
					fmt.Fprintf(w, `{"authorizationUrl":%q}`, authURL)
				case "/api/local-model/status":
					fmt.Fprintf(w, `{"connected":true,"signInStatus":"failed","signInError":%q}`, detail)
				case "/api/local-model/claude/status":
					fmt.Fprint(w, `{"installed":false}`)
				case "/api/local-model/cancel":
					cancelled.Add(1)
					fmt.Fprint(w, `{"ok":true}`)
				default:
					t.Error("unexpected login endpoint", r.URL.Path)
				}
			}))
			defer fixture.Close()
			var stdout, stderr bytes.Buffer
			w := &workspace{lang: lang, store: store, config: config, out: &stdout, errOut: &stderr, noBrowser: true, runtime: &Runtime{base: fixture.URL, secret: "fixture", client: fixture.Client()}}
			ctx, cancel := context.WithTimeout(core.WithLanguage(t.Context(), lang), 5*time.Second)
			defer cancel()
			err = w.login(ctx, "chatgpt")
			if err == nil || !strings.Contains(err.Error(), detail) || cancelled.Load() != 1 || stdout.Len() != 0 {
				t.Fatal("login failure was hidden or previous connection mistaken for success", err, stdout.String())
			}
			if err := w.status(ctx); err != nil {
				t.Fatal(err)
			}
			visible := strings.ToLower(strings.ReplaceAll(stderr.String(), authURL, "") + stdout.String() + err.Error())
			for _, brand := range []string{"chatgpt", "openai", "claude", "anthropic", "openrouter"} {
				if strings.Contains(visible, brand) {
					t.Fatalf("connection copy names %q: %s", brand, visible)
				}
			}
		})
	}
}

func TestCLIInvalidGrantStartsAtMostOneFreshAuthorization(t *testing.T) {
	for _, succeeds := range []bool{true, false} {
		t.Run(fmt.Sprint(succeeds), func(t *testing.T) {
			store, config, err := OpenStore(t.TempDir(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			var connects, cancels atomic.Int32
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/local-model/connect":
					attempt := connects.Add(1)
					fmt.Fprintf(w, `{"authorizationUrl":"https://auth.openai.com/api/accounts/authorize?attempt=%d"}`, attempt)
				case "/api/local-model/status":
					if connects.Load() == 2 && succeeds {
						fmt.Fprint(w, `{"connected":true,"signInStatus":"connected"}`)
					} else {
						fmt.Fprint(w, `{"connected":false,"signInStatus":"failed","signInError":"授权码无效，可能已过期或与本次登录不匹配，请重新授权。（HTTP 400）","signInRetryable":true}`)
					}
				case "/api/local-model/cancel":
					cancels.Add(1)
					fmt.Fprint(w, `{"ok":true}`)
				default:
					t.Error("unexpected login request", r.URL.Path)
				}
			}))
			defer fixture.Close()
			var stdout, stderr bytes.Buffer
			w := &workspace{store: store, config: config, out: &stdout, errOut: &stderr, noBrowser: true, runtime: &Runtime{base: fixture.URL, secret: "fixture", client: fixture.Client()}}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			err = w.login(ctx, "chatgpt")
			if (err == nil) != succeeds || connects.Load() != 2 {
				t.Fatal("authorization recovery was missing or unbounded", err, connects.Load())
			}
			wantCancels := int32(2)
			if succeeds {
				wantCancels = 1
			}
			if cancels.Load() != wantCancels || !strings.Contains(stderr.String(), "attempt=1") || !strings.Contains(stderr.String(), "attempt=2") {
				t.Fatal("fresh authorization was not isolated and cleaned up", cancels.Load(), stderr.String())
			}
		})
	}
}
