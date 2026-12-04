package accounts

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const statsPage, statsMaxPages = 1000, 10

var weekdayKeys = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

type statGroup struct {
	Key     string   `json:"key"`
	Count   int      `json:"count"`
	WinRate *float64 `json:"winRate"`
	AvgRR   *float64 `json:"avgRR"`
}

type calibrationBucket struct {
	Bucket  string   `json:"bucket"`
	Count   int      `json:"count"`
	WinRate *float64 `json:"winRate"`
}

type journalStats struct {
	Total                 int                 `json:"total"`
	Closed                int                 `json:"closed"`
	WinRate               *float64            `json:"winRate"`
	AvgRR                 *float64            `json:"avgRR"`
	ExpectancyPlanned     *float64            `json:"expectancyPlanned"`
	ByWeekday             []statGroup         `json:"byWeekday"`
	ByDirection           []statGroup         `json:"byDirection"`
	ByAnalysisType        []statGroup         `json:"byAnalysisType"`
	BySymbol              []statGroup         `json:"bySymbol"`
	ConfidenceCalibration []calibrationBucket `json:"confidenceCalibration"`
	GeneratedAt           string              `json:"generatedAt"`
	// Truncated means the journal holds more notes than one request reads; Window then names what was counted.
	Truncated bool         `json:"truncated"`
	Window    *statsWindow `json:"window,omitempty"`
}

type statsWindow struct {
	Notes          int    `json:"notes"`
	OldestNoteDate string `json:"oldestNoteDate,omitempty"`
}

// tally counts one group. Win rate and average R:R are over closed notes only
// (win, loss, breakeven); avgRR is the planned risk_reward, not a realized R.
type tally struct {
	count, closed, wins, losses, rrN int
	rrSum, winRRSum                  float64
}

func (t *tally) add(note map[string]any) {
	t.count++
	o := core.String(note["outcome"])
	if o != "win" && o != "loss" && o != "breakeven" {
		return
	}
	t.closed++
	if o == "loss" {
		t.losses++
	}
	rr, hasRR := positive(note["risk_reward"])
	if o == "win" {
		t.wins++
		t.winRRSum += rr
	}
	if hasRR {
		t.rrSum += rr
		t.rrN++
	}
}

// expectancy is planned R per closed note: a win pays its planned R:R (0 when unrecorded), a loss costs 1R, breakeven is 0R.
func (t *tally) expectancy() *float64 {
	if t.closed == 0 || t.rrN == 0 {
		return nil
	}
	return rounded((t.winRRSum - float64(t.losses)) / float64(t.closed))
}

func (t *tally) winRate() *float64 {
	if t.closed == 0 {
		return nil
	}
	return rounded(float64(t.wins) / float64(t.closed))
}

func (t *tally) avgRR() *float64 {
	if t.rrN == 0 {
		return nil
	}
	return rounded(t.rrSum / float64(t.rrN))
}

func (t *tally) group(key string) statGroup {
	return statGroup{Key: key, Count: t.count, WinRate: t.winRate(), AvgRR: t.avgRR()}
}

func positive(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	n := core.Number(v)
	return n, n > 0
}

func rounded(n float64) *float64 {
	r := math.Round(n*1e4) / 1e4
	return &r
}

// noteWeekday reads the stored note_date as a New York trading day; created_at is the fallback for rows without one.
func noteWeekday(note map[string]any, ny *time.Location) (string, bool) {
	t, err := time.ParseInLocation("2006-01-02", core.String(note["note_date"]), ny)
	if err != nil {
		created, e := time.Parse(time.RFC3339, core.String(note["created_at"]))
		if e != nil {
			return "", false
		}
		t = created.In(ny)
	}
	return weekdayKeys[(int(t.Weekday())+6)%7], true
}

func ordered(groups map[string]*tally, keys []string) []statGroup {
	out := []statGroup{}
	for _, k := range keys {
		if g := groups[k]; g != nil {
			out = append(out, g.group(k))
		}
	}
	return out
}

func byCount(groups map[string]*tally, limit int) []statGroup {
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if groups[keys[i]].count != groups[keys[j]].count {
			return groups[keys[i]].count > groups[keys[j]].count
		}
		return keys[i] < keys[j]
	})
	if limit > 0 && len(keys) > limit {
		keys = keys[:limit]
	}
	return ordered(groups, keys)
}

func computeJournalStats(notes []any, now time.Time) journalStats {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		ny = time.UTC
	}
	all := tally{}
	weekday, direction, analysis, symbol, confidence := map[string]*tally{}, map[string]*tally{}, map[string]*tally{}, map[string]*tally{}, map[string]*tally{}
	put := func(groups map[string]*tally, key string, note map[string]any) {
		if groups[key] == nil {
			groups[key] = &tally{}
		}
		groups[key].add(note)
	}
	for _, x := range notes {
		note := core.Object(x)
		all.add(note)
		if day, ok := noteWeekday(note, ny); ok {
			put(weekday, day, note)
		}
		dir := core.String(note["direction"])
		if dir != "long" && dir != "short" {
			dir = "neutral"
		}
		put(direction, dir, note)
		kind := strings.TrimSpace(core.String(note["analysis_type"]))
		if kind == "" {
			kind = "unknown"
		}
		put(analysis, kind, note)
		if sym := core.String(note["symbol_base"]); sym != "" {
			put(symbol, sym, note)
		}
		if c, ok := positive(note["confidence"]); ok && c <= 5 {
			put(confidence, strconv.Itoa(int(math.Round(c))), note)
		}
	}
	stats := journalStats{
		Total:             all.count,
		Closed:            all.closed,
		WinRate:           all.winRate(),
		AvgRR:             all.avgRR(),
		ExpectancyPlanned: all.expectancy(),
		ByWeekday:         ordered(weekday, weekdayKeys),
		ByDirection:       ordered(direction, []string{"long", "short", "neutral"}),
		ByAnalysisType:    byCount(analysis, 0),
		BySymbol:          byCount(symbol, 8),
		GeneratedAt:       iso(now),
	}
	stats.ConfidenceCalibration = []calibrationBucket{}
	for _, k := range []string{"1", "2", "3", "4", "5"} {
		if g := confidence[k]; g != nil {
			stats.ConfidenceCalibration = append(stats.ConfidenceCalibration, calibrationBucket{Bucket: k, Count: g.count, WinRate: g.winRate()})
		}
	}
	return stats
}

func (s *Service) journalStats(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	notes := []any{}
	truncated := false
	// shortcut: reads at most statsPage*statsMaxPages notes per request and flags the rest as truncated; move the aggregation into SQL if users exceed that.
	for page := 0; page < statsMaxPages; page++ {
		limit := statsPage
		if page == statsMaxPages-1 {
			limit++ // one extra row tells a journal of exactly the cap from a larger one
		}
		v, e := s.sb(r.Context(), "GET", "trade_notes?"+query(map[string]string{
			"user_id": "eq." + uid,
			"select":  "symbol_base,note_date,direction,risk_reward,outcome,confidence,analysis_type,created_at",
			"order":   "note_date.desc,created_at.desc,id.desc",
			"limit":   strconv.Itoa(limit),
			"offset":  strconv.Itoa(page * statsPage),
		}), nil, "")
		if e != nil {
			fail(w, 500, core.RequestLanguage(r).Text("暂时无法计算交易日志统计。", "Failed to compute journal stats"))
			return
		}
		rows := core.Array(v)
		if len(rows) > statsPage {
			rows, truncated = rows[:statsPage], true
		}
		notes = append(notes, rows...)
		if len(rows) < statsPage {
			break
		}
	}
	stats := computeJournalStats(notes, s.now())
	if truncated {
		stats.Truncated = true
		stats.Window = &statsWindow{Notes: len(notes), OldestNoteDate: core.String(core.Object(notes[len(notes)-1])["note_date"])}
	}
	core.JSON(w, 200, stats)
}
