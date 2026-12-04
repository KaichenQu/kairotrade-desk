package accounts

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func note(date, dir, outcome string, rr, confidence any, kind, sym string) map[string]any {
	return map[string]any{"note_date": date, "created_at": "2026-10-01T12:00:00Z", "direction": dir, "outcome": outcome, "risk_reward": rr, "confidence": confidence, "analysis_type": kind, "symbol_base": sym}
}

func TestComputeJournalStats(t *testing.T) {
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	many := []any{
		note("2026-10-16", "long", "win", 2.0, 4.0, "price_action", "MES"), // Fri
		note("2026-10-16", "long", "loss", 3.0, 4.0, "price_action", "MES"),
		note("2026-10-19", "short", "win", 1.0, 2.0, "", "MNQ"), // Mon
		note("2026-10-19", "short", "breakeven", nil, 2.0, "orderflow", "MNQ"),
		note("2026-10-20", "neutral", "open", 5.0, nil, "orderflow", "NQ"), // Tue, not closed
		// No note_date: created_at 02:00 UTC Monday is still Sunday evening in New York.
		map[string]any{"created_at": "2026-10-19T02:00:00Z", "direction": "long", "outcome": "unknown", "symbol_base": "ES"},
	}
	for i := 0; i < 9; i++ {
		many = append(many, note("2026-10-21", "long", "open", nil, nil, "x", "S"+string(rune('A'+i))))
	}
	cases := []struct {
		name  string
		notes []any
		want  string
	}{
		{"empty", nil, `{"total":0,"closed":0,"winRate":null,"avgRR":null,"expectancyPlanned":null,"byWeekday":[],"byDirection":[],"byAnalysisType":[],"bySymbol":[],"confidenceCalibration":[],"generatedAt":"2026-10-23T12:00:00.000Z","truncated":false}`},
		{"one open note", []any{note("2026-10-16", "long", "open", 2.0, 3.0, "manual", "MES")}, `{"total":1,"closed":0,"winRate":null,"avgRR":null,"expectancyPlanned":null,"byWeekday":[{"key":"fri","count":1,"winRate":null,"avgRR":null}],"byDirection":[{"key":"long","count":1,"winRate":null,"avgRR":null}],"byAnalysisType":[{"key":"manual","count":1,"winRate":null,"avgRR":null}],"bySymbol":[{"key":"MES","count":1,"winRate":null,"avgRR":null}],"confidenceCalibration":[{"bucket":"3","count":1,"winRate":null}],"generatedAt":"2026-10-23T12:00:00.000Z","truncated":false}`},
		{"one win", []any{note("2026-10-16", "short", "win", 2.5, nil, "manual", "MES")}, `{"total":1,"closed":1,"winRate":1,"avgRR":2.5,"expectancyPlanned":2.5,"byWeekday":[{"key":"fri","count":1,"winRate":1,"avgRR":2.5}],"byDirection":[{"key":"short","count":1,"winRate":1,"avgRR":2.5}],"byAnalysisType":[{"key":"manual","count":1,"winRate":1,"avgRR":2.5}],"bySymbol":[{"key":"MES","count":1,"winRate":1,"avgRR":2.5}],"confidenceCalibration":[],"generatedAt":"2026-10-23T12:00:00.000Z","truncated":false}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, _ := json.Marshal(computeJournalStats(c.notes, now))
			if string(got) != c.want {
				t.Fatalf("\n got %s\nwant %s", got, c.want)
			}
		})
	}
	t.Run("breakeven counts as 0R", func(t *testing.T) {
		s := computeJournalStats([]any{note("2026-10-16", "long", "win", 2.0, nil, "m", "MES"), note("2026-10-16", "long", "breakeven", nil, nil, "m", "MES")}, now)
		// (2R win + 0R breakeven) / 2 closed; counting breakeven as −1R would give 0.5.
		if *s.WinRate != 0.5 || *s.ExpectancyPlanned != 1 {
			t.Fatalf("%+v", s)
		}
		s = computeJournalStats([]any{note("2026-10-16", "long", "loss", 2.0, nil, "m", "MES"), note("2026-10-16", "long", "win", nil, nil, "m", "MES")}, now)
		if *s.ExpectancyPlanned != -0.5 {
			t.Fatalf("a win without R:R adds 0R, a loss costs 1R: %+v", s)
		}
	})
	t.Run("many mixed", func(t *testing.T) {
		s := computeJournalStats(many, now)
		// Closed: win, loss, win, breakeven → 2/4; planned R:R over closed notes with one: (2+3+1)/3;
		// expectancy (2+1 − 1 loss) / 4 closed = 0.5R, the breakeven adding 0R.
		if s.Total != 15 || s.Closed != 4 || *s.WinRate != 0.5 || *s.AvgRR != 2 || *s.ExpectancyPlanned != 0.5 {
			t.Fatalf("%+v", s)
		}
		days := map[string]int{}
		for _, g := range s.ByWeekday {
			days[g.Key] = g.Count
		}
		if len(s.ByWeekday) != 5 || s.ByWeekday[0].Key != "mon" || s.ByWeekday[4].Key != "sun" || days["fri"] != 2 || days["mon"] != 2 || days["sun"] != 1 || days["wed"] != 9 {
			t.Fatalf("%+v", s.ByWeekday)
		}
		if d := s.ByDirection; len(d) != 3 || d[0].Key != "long" || d[0].Count != 12 || *d[0].WinRate != 0.5 || d[1].Key != "short" || *d[1].WinRate != 0.5 || *d[1].AvgRR != 1 || d[2].WinRate != nil {
			t.Fatalf("%+v", d)
		}
		if len(s.BySymbol) != 8 || s.BySymbol[0].Key != "MES" || s.BySymbol[1].Key != "MNQ" || s.BySymbol[0].Count != 2 {
			t.Fatalf("%+v", s.BySymbol)
		}
		kinds := map[string]statGroup{}
		for _, g := range s.ByAnalysisType {
			kinds[g.Key] = g
		}
		if kinds["unknown"].Count != 2 || *kinds["unknown"].WinRate != 1 || kinds["x"].Count != 9 || kinds["x"].WinRate != nil || s.ByAnalysisType[0].Key != "x" {
			t.Fatalf("%+v", s.ByAnalysisType)
		}
		if c := s.ConfidenceCalibration; len(c) != 2 || c[0].Bucket != "2" || *c[0].WinRate != 0.5 || c[1].Bucket != "4" || c[1].Count != 2 || *c[1].WinRate != 0.5 {
			t.Fatalf("%+v", c)
		}
	})
}

func TestJournalStatsEndpointReadsOnlyCallerNotes(t *testing.T) {
	_, mux := fixture(map[string]string{"SUPABASE_URL": "https://example.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "test"}, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/trade_notes") || q.Get("user_id") != "eq.alice" || q.Get("offset") != "0" || strings.Contains(q.Get("select"), "r2_key") {
			t.Fatal(r.URL)
		}
		return response(200, []any{note("2026-10-16", "long", "win", 2.0, 4.0, "manual", "MES")}), nil
	})
	w := invoke(mux, "GET", "/api/journal/stats", nil, "", "alice", "")
	data := decoded(t, w)
	if w.Code != 200 || data["total"] != float64(1) || data["winRate"] != float64(1) || data["expectancyPlanned"] != float64(2) {
		t.Fatal(w.Code, data)
	}
	if w = invoke(mux, "GET", "/api/journal/stats", nil, "", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestJournalStatsFlagsTheReadCap(t *testing.T) {
	for _, c := range []struct {
		name      string
		stored    int
		truncated bool
	}{
		{"under the cap", 2500, false},
		{"exactly the cap", statsPage * statsMaxPages, false},
		{"over the cap", statsPage*statsMaxPages + 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, mux := fixture(map[string]string{"SUPABASE_URL": "https://example.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "test"}, func(r *http.Request) (*http.Response, error) {
				offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
				limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
				rows := []any{}
				for i := offset; i < offset+limit && i < c.stored; i++ {
					date := "2026-10-16"
					if i == statsPage*statsMaxPages-1 {
						date = "2025-01-02" // the oldest note inside the read window
					}
					rows = append(rows, note(date, "long", "win", 2.0, nil, "m", "MES"))
				}
				return response(200, rows), nil
			})
			data := decoded(t, invoke(mux, "GET", "/api/journal/stats", nil, "", "alice", ""))
			window, hasWindow := data["window"].(map[string]any)
			if data["truncated"] != c.truncated || hasWindow != c.truncated || data["total"] != float64(min(c.stored, statsPage*statsMaxPages)) {
				t.Fatal(data["truncated"], data["window"], data["total"])
			}
			if c.truncated && (window["notes"] != float64(statsPage*statsMaxPages) || window["oldestNoteDate"] != "2025-01-02") {
				t.Fatal(window)
			}
		})
	}
}
