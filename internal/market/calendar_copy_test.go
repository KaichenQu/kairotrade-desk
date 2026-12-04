package market

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

// Both languages shorten the warning only on the calendar page, including for legacy snapshots.
func TestCalendarWarningShortOnlyOnThePage(t *testing.T) {
	s := evidenceService(t)
	legacy := "ForexFactory nextweek 日程未取得，日历覆盖不完整。"
	value := M{"status": "partial", "items": normalizeCalendar(calendarFixture()), "asOf": iso(s.now()), "fetchedAt": iso(s.now()), "warnings": []string{legacy, "thisweek"}, "slot": publicSlot(s.now())}
	if err := s.app.Cache.SetShared(context.Background(), publicKey("official-calendar", "us"), value, officialStale); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		lang               core.Language
		nextWeek, thisWeek string
		coverage           string
	}{
		{core.English, "Some events next week are unavailable.", "Some events this week are unavailable.", "coverage is incomplete"},
		{core.Chinese, "下周部分日程暂不可用。", "本周部分日程暂不可用。", "日历覆盖不完整"},
	} {
		w := httptest.NewRecorder()
		s.Calendar(w, httptest.NewRequest("GET", "/api/calendar?lang="+string(tc.lang), nil))
		var body M
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
			t.Fatal(w.Code, err, w.Body.String())
		}
		warnings := arr(body["warnings"])
		if len(warnings) != 2 || warnings[0] != tc.nextWeek || warnings[1] != tc.thisWeek {
			t.Fatal(tc.lang, warnings)
		}
		checkCalendarProviderCopy(t, body)
		// Each row states for itself whether it is unofficial: the official schedule is not, the weekly feed is.
		official, unofficial := 0, 0
		for _, raw := range arr(body["events"]) {
			switch obj(raw)["unofficial"] {
			case false:
				official++
			case true:
				unofficial++
			default:
				t.Fatal("event without its own unofficial flag", raw)
			}
		}
		if official == 0 || unofficial == 0 {
			t.Fatal("want official and unofficial rows", official, unofficial, body["events"])
		}
		evidence, err := s.ResearchEvidence(core.WithLanguage(context.Background(), tc.lang), "calendar", "")
		if err != nil {
			t.Fatal(err)
		}
		warnings = arr(evidence["warnings"])
		if len(warnings) != 2 {
			t.Fatal("research evidence lost warnings", warnings)
		}
		for _, warning := range warnings {
			if !strings.Contains(str(warning), tc.coverage) {
				t.Fatal("research evidence lost the full warning", evidence["warnings"])
			}
		}
		checkCalendarProviderCopy(t, evidence)
	}
}

func checkCalendarProviderCopy(t *testing.T, body M) {
	t.Helper()
	if b, _ := json.Marshal(body); marketProviderName.Match(b) || strings.Contains(string(b), "http") {
		t.Fatal("provider name or link in calendar response", string(b))
	}
	if label := str(obj(body["source"])["label"]); marketProviderName.MatchString(label) {
		t.Fatal("calendar source label", label)
	}
	for _, warning := range arr(body["warnings"]) {
		if marketProviderName.MatchString(str(warning)) {
			t.Fatal("provider name in calendar warning", warning)
		}
	}
}
