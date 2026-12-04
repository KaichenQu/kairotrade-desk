package strategy

import (
	"context"
	"strconv"
	"testing"

	"kairotrade/internal/core"
)

func TestImportOccupiedSlugsDoNotConsumeRetries(t *testing.T) {
	s, store, _ := importFixture(t)
	for i := 1; i <= 8; i++ {
		slug := "test"
		if i > 1 {
			slug += "-" + strconv.Itoa(i)
		}
		store.rows = append(store.rows, Strategy{Slug: slug})
	}
	s.SetImporter(func(context.Context, string) (ImportResult, error) {
		d := simple()
		d.Name = "Test"
		return ImportResult{Definition: d}, nil
	})
	status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
	if status != 200 || out["strategy"].(map[string]any)["slug"] != "test-9" {
		t.Fatal(status, out)
	}
}
