package accounts

import (
	"kairotrade/internal/core"
	"strings"
	"testing"
	"time"
)

func TestSentimentPrivateKeyAndLegacyFallback(t *testing.T) {
	_, mux := sentimentFixture(t, sentimentEnv(), nil)
	key, err := sentimentSvc.sentimentKey()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := core.PrivateKey("owner", "sentiment", "digest")
	if key != want {
		t.Fatal(key, want)
	}
	old := sentimentDigest{GeneratedAt: "2026-10-27T08:00:00Z", Items: []sentimentItem{}}
	if err = sentimentSvc.app.Cache.SetShared(t.Context(), legacySentimentKey, old, time.Hour); err != nil {
		t.Fatal(err)
	}
	// A new scoped digest wins over the one-release fallback.
	newer := sentimentDigest{GeneratedAt: "2026-10-28T08:00:00Z", Items: []sentimentItem{}}
	if err = sentimentSvc.app.Cache.SetShared(t.Context(), key, newer, time.Hour); err != nil {
		t.Fatal(err)
	}
	w := invoke(mux, "GET", "/api/sentiment", nil, "", "owner", "")
	if !strings.Contains(w.Body.String(), newer.GeneratedAt) {
		t.Fatal(w.Body.String())
	}
	delete(sentimentSvc.app.Env, "OWNER_USER_ID")
	delete(sentimentSvc.app.Env, "OWNER_EMAIL")
	if _, err = sentimentSvc.sentimentKey(); err == nil {
		t.Fatal("empty owner accepted")
	}
}
