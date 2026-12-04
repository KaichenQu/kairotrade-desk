package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLegacyRoleConfigAndSessionLoadWithoutSelectingResearch(t *testing.T) {
	root := t.TempDir()
	store, config, err := OpenStore(root, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	if err := store.write("config.json", map[string]any{
		"owner": config.Owner, "provider": "codex", "agent": "retired-role", "customFocus": strings.Repeat("ignored", 500),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.write(filepath.Join("sessions", id+".json"), map[string]any{
		"id": id, "updated": time.Now(), "agent": "custom", "customFocus": "ignored session focus",
		"messages": []Message{{"user", "saved question"}, {"assistant", "saved answer"}},
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, config, err = OpenStore(root, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := validConfig(config); err != nil {
		t.Fatal("legacy role affected config validation", err)
	}
	requests := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.URL.Path != "/api/research/run" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected research request", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- body
		fmt.Fprint(w, "data: {\"text\":\"new answer\"}\n\ndata: {\"phase\":\"complete\"}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	var out, errOut bytes.Buffer
	w := &workspace{store: store, config: config, runtime: &Runtime{base: server.URL, client: server.Client()}, out: &out, errOut: &errOut, json: true}
	if err := w.resume(id); err != nil || len(w.session.Messages) != 2 || w.session.Messages[0].Content != "saved question" {
		t.Fatal("legacy session did not resume", err, w.session)
	}
	if err := w.ask(context.Background(), "new question", "NVDA", true); err != nil {
		t.Fatal(err)
	}
	body := <-requests
	if body["question"] != "new question" || body["symbol"] != "NVDA" || body["provider"] != "codex" {
		t.Fatal("research input changed", body)
	}
	for _, key := range []string{"agent", "customFocus"} {
		if _, exists := body[key]; exists {
			t.Fatal("legacy choice reached research", key)
		}
	}
	if err := store.SaveConfig(config); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", filepath.Join("sessions", id+".json")} {
		var saved map[string]any
		if err := store.read(name, &saved); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"agent", "customFocus"} {
			if _, exists := saved[key]; exists {
				t.Fatal("retired choice was persisted again", name, key)
			}
		}
	}
	if len(w.session.Messages) != 4 || w.session.Messages[3].Content != "new answer" {
		t.Fatal("resumed conversation changed", w.session)
	}
}
