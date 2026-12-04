package market

import (
	"context"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuoteResolvesExchange(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		return htmlResponse(`{"chart":{"result":[{"meta":{"symbol":"BA","exchangeName":"NYQ","regularMarketPrice":100,"previousClose":90}}]}}`, 200), nil
	})
	v, err := s.fetchQuote(context.Background(), "BA")
	if err != nil || v["exchange"] != "NYSE" {
		t.Fatal(v, err)
	}
}
func TestPicksDateAndOwnerCapability(t *testing.T) {
	s, _ := testService(t, nil)
	dir := t.TempDir()
	s.app.Env["PICKS_DIR"] = dir
	if err := os.WriteFile(filepath.Join(dir, "Selected-2026-10-21.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.picks(w, httptest.NewRequest("GET", "/api/picks", nil))
	if !strings.Contains(w.Body.String(), `"date":"2026-10-21"`) {
		t.Fatal(w.Body.String())
	}
	s.app.Env["OWNER_USER_ID"] = "owner"
	s.app.Env["APCA_API_KEY_ID"] = "test"
	s.app.Env["APCA_API_SECRET_KEY"] = "test"
	if s.optionsAvailable(core.User{}) || s.optionsAvailable(core.User{ID: "other"}) || !s.optionsAvailable(core.User{ID: "owner"}) {
		t.Fatal("capability")
	}
}
