package ai

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func failureLogs(t *testing.T, output *bytes.Buffer) []map[string]any {
	t.Helper()
	events := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			t.Fatal(line)
		}
		if event["msg"] == "request_failed" {
			if _, ok := event["request_id"]; !ok {
				t.Fatal("failure log without request_id", line)
			}
			events = append(events, event)
		}
	}
	return events
}
