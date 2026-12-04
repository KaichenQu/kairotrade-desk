package strategy

import (
	"strconv"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestDetailUnresolvedSignalsAndActiveBound(t *testing.T) {
	for _, count := range []int{101, 501} {
		s, store, _ := serviceFixture(t)
		for i := 0; i < count; i++ {
			store.signals = append(store.signals, Signal{StrategyID: "builtin", Symbol: strconv.Itoa(i), Status: "unresolved", SignalAt: s.now().Add(-time.Duration(i) * time.Minute)})
		}
		for i := 0; i < 110; i++ {
			store.signals = append(store.signals, Signal{StrategyID: "builtin", Symbol: "ended", Status: "exit", SignalAt: s.now().Add(time.Duration(i) * time.Minute)})
		}
		status, out := callAPI(t, s, "GET", "/api/strategies/c41-core-v2", "", core.User{ID: "user"})
		rows := out["signals"].([]any)
		if status != 200 || len(rows) != min(count, 500)+100 || out["openCount"] != float64(0) {
			t.Fatal(status, len(rows), out["openCount"])
		}
		for i := 0; i < min(count, 500); i++ {
			row := rows[i].(map[string]any)
			if row["status"] != "unresolved" || row["symbol"] != strconv.Itoa(i) {
				t.Fatal("active ordering/cap", i, row)
			}
		}
	}
}

func TestDisplayLimitDoesNotTruncateTracking(t *testing.T) {
	for _, withOpen := range []bool{false, true} {
		s, store, _ := serviceFixture(t)
		for i := 0; i < 501; i++ {
			store.signals = append(store.signals, Signal{StrategyID: "builtin", Symbol: "UNRESOLVED", Status: "unresolved", SignalAt: s.now().Add(-time.Duration(i) * time.Minute)})
		}
		wantUniverse, wantOpen := float64(4), float64(0)
		if withOpen {
			store.signals = append(store.signals, Signal{StrategyID: "builtin", Symbol: "OLD", Status: "open", SignalAt: s.now().Add(-1000 * time.Minute)})
			wantUniverse, wantOpen = 5, 1
		}
		status, detail := callAPI(t, s, "GET", "/api/strategies/c41-core-v2", "", core.User{ID: "user"})
		if status != 200 || len(detail["signals"].([]any)) != 500 || detail["universeCount"] != wantUniverse || detail["openCount"] != wantOpen {
			t.Fatal(status, detail["universeCount"], detail["openCount"])
		}
		status, list := callAPI(t, s, "GET", "/api/strategies", "", core.User{ID: "user"})
		if status != 200 || list["strategies"].([]any)[0].(map[string]any)["openCount"] != wantOpen {
			t.Fatal(status, list)
		}
	}
}
