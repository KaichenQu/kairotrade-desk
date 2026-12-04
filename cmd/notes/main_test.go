package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	panic("unexpected cloud request")
}
func TestNotesCommandValidationAndDrySync(t *testing.T) {
	root := t.TempDir()
	app := &core.App{Root: root, Env: map[string]string{"OWNER_USER_ID": "test-owner", "VAULT_DIR": root}, Client: &http.Client{Transport: offlineTransport{}}}
	for _, args := range [][]string{nil, {"unknown"}, {"sync", "--unknown"}, {"rebuild", "unexpected"}} {
		if err := run(context.Background(), args, app, io.Discard); err == nil {
			t.Fatal("invalid command accepted", args)
		}
	}
	dir := filepath.Join(root, "Daily", "Trades")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "261017-NVDA.md"), []byte("---\nticker: NVDA\n---\nObservation"), 0600)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"sync", "--dry-run"}, app, &out); err != nil || !strings.Contains(out.String(), "1 scanned, 1 written") {
		t.Fatal(out.String(), err)
	}
	if err := run(context.Background(), []string{"rebuild", "--dry-run"}, app, io.Discard); err == nil {
		t.Fatal("unconfigured R2 rebuild accepted")
	}
}
