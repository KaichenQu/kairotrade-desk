package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"kairotrade/internal/scan"
)

func TestPaidCommenterConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, key, model string
		want             bool
	}{
		{"unset", "", "", false},
		{"configured", "fixture-key", "", true},
		{"unpriced", "fixture-key", "unpriced-override", false},
		{"unset_unpriced", "", "private-unpriced-model", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &core.App{Env: map[string]string{"ANTHROPIC_API_KEY": tc.key, "ANTHROPIC_MODEL": tc.model}}
			var logs bytes.Buffer
			app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			paid := scan.PaidCommenter(app)
			if tc.name == "unpriced" {
				var event map[string]any
				if json.Unmarshal(logs.Bytes(), &event) != nil || event["level"] != "WARN" || event["msg"] != "paid_commenter_unpriced_model" || event["variable"] != "ANTHROPIC_MODEL" || len(event) != 4 || strings.Contains(logs.String(), tc.model) || strings.Contains(logs.String(), tc.key) {
					t.Fatal("unpriced warning", logs.String())
				}
			} else if logs.Len() != 0 {
				t.Fatal("unexpected startup warning", logs.String())
			}
			// A missing key must leave the scan interface itself nil, rather than a typed nil.
			if (paid != nil) != tc.want {
				t.Fatal("paid commenter configuration", paid)
			}
			if tc.want {
				if _, ok := paid.(*llm.AnthropicCommenter); !ok {
					t.Fatal("wrong paid adapter")
				}
			}
		})
	}
}
