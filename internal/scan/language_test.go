package scan

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScanCommentLanguageAfterStoreReload(t *testing.T) {
	s, _, _ := fixtureService(t)
	run := sampleRun(t)
	run.Rows[0].Free.TextEn = "Buyers remain active."
	run.Rows[0].Free.CatalystEn = "Earnings next week."
	if err := s.store.Save(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ query, comment, catalyst, risk string }{
		{"", "Buyers remain active.", "Earnings next week.", "Earnings approaching"},
		{"?lang=zh", "等待触发", "known", "财报临近"},
		{"?lang=en", "Buyers remain active.", "Earnings next week.", "Earnings approaching"},
	} {
		w := apiResponse(t, s, "/api/scan"+tc.query, "alice")
		var body struct{ Candidates []candidateView }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || len(body.Candidates) != 1 {
			t.Fatalf("got %d %s (%v)", w.Code, w.Body, err)
		}
		row := body.Candidates[0]
		if row.Comment == nil || *row.Comment != tc.comment || row.Catalyst == nil || *row.Catalyst != tc.catalyst ||
			len(row.RiskFlags) != 1 || row.RiskFlags[0] != tc.risk || strings.Contains(w.Body.String(), "commentEn") {
			t.Fatalf("request %q returned %s", tc.query, w.Body)
		}
	}
}

func TestScanSaveSurvivesCacheOutageForEnglishComments(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	run.Rows[0].Free.TextEn = "Buyers remain active."
	_ = f.app.Cache.Close()
	if err := s.store.Save(t.Context(), run); err != nil || f.saved["candidates"] == nil {
		t.Fatal(err, f.saved)
	}
}
