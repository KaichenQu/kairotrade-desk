package market

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kairotrade/internal/core"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

func assertGolden(t *testing.T, path string, value any) {
	t.Helper()
	got, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err, "(run with -update to create it)")
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed:\n%s", path, got)
	}
}

// evidenceService seeds every public snapshot ResearchEvidence reads, built by the production normalizers.
func evidenceService(t *testing.T) *Service {
	t.Helper()
	cache := core.NewCache("")
	t.Cleanup(func() { cache.Close() })
	s := New(&core.App{Env: map[string]string{"SEC_USER_AGENT": "KairoTrade/1.0 (+https://app.example.com)", "FINNHUB_API_KEY": "fixture"}, Cache: cache})
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	slot := publicSlot(now)
	seed := func(kind, id string, value M) {
		value["slot"] = slot
		if err := cache.SetShared(context.Background(), publicKey(kind, id), value, officialStale); err != nil {
			t.Fatal(err)
		}
	}
	cot, err := normalizeCOT(cotFixture(), now)
	if err != nil {
		t.Fatal(err)
	}
	seed("official-cot", "us", cot)
	seed("official-calendar", "us", M{"status": "ready", "items": normalizeCalendar(calendarFixture()), "asOf": iso(now), "fetchedAt": iso(now), "warnings": []string{}})
	macro, err := normalizeMacro(decodeMacro(t, macroFixture()), now)
	if err != nil {
		t.Fatal(err)
	}
	seed("official-macro", "us", macro)
	seed("official-sec-tickers", "us", M{"tickers": M{"NVDA": M{"cik": 1045810, "title": "NVIDIA CORP"}}, "fetchedAt": iso(now)})
	seed("official-sec-filings", "0001045810", normalizeFilings(secFixture(), 1045810, now))
	articles := []any{}
	for i, ticker := range []any{"NVDA", "AAPL,nvda", nil, "MSFT", "NVDA", "NVDA", "NVDA", "NVDA", "NVDA"} {
		articles = append(articles, M{"title": "Headline " + string(rune('A'+i)), "description": "body", "sources": []string{"Wire"}, "url": "https://news.example/" + string(rune('a'+i)), "published_at": iso(now.Add(-time.Duration(i) * time.Hour)), "ticker": ticker, "image_url": nil})
	}
	seed("news", "general", M{"articles": articles, "translationStatus": "translated", "fetchedAt": now.UnixMilli()})
	return s
}

func TestResearchEvidenceGolden(t *testing.T) {
	s := evidenceService(t)
	for _, tc := range []struct{ name, kind, symbol string }{
		{"fundamental", "fundamental", "NVDA"},
		{"events-filings", "events-filings", "NVDA"},
		{"events-news", "events-news", "NVDA"},
		{"events-news-all", "events-news", ""},
		{"macro", "macro", ""},
		{"cot", "cot", "CME_MINI:MES1!"},
		{"calendar", "calendar", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := s.ResearchEvidence(context.Background(), tc.kind, tc.symbol)
			if err != nil {
				t.Fatal(err)
			}
			assertGolden(t, filepath.Join("testdata", "research_evidence", tc.name+".json"), value)
		})
	}
	for _, tc := range []struct{ kind, symbol string }{{"fundamental", "../x"}, {"cot", "AAPL"}, {"unknown", "NVDA"}, {"fundamental", "MSFT"}} {
		if value, err := s.ResearchEvidence(context.Background(), tc.kind, tc.symbol); err == nil {
			t.Fatal("expected an error", tc, value)
		}
	}
}
