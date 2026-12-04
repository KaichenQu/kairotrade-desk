package priceaction

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The level audit over the replay cache, skipped unless KAIRO_REPLAY names the run: the plans the desk shows (pending
// at the last closed bar of the last replayWindow bars) at every bar of the daily history, of weekly and monthly bars
// resampled from it, and of the hourly history. No plan may have a level at or below zero, a reward under minReward×risk,
// a risk over maxRisk ATR or an entry over maxReach ATR from the last close. KAIRO_LEVELS_DUMP names a
// file that gets one JSON line per plan for the audit tables.
func TestReplayLevels(t *testing.T) {
	if os.Getenv("KAIRO_REPLAY") == "" {
		t.Skip("set KAIRO_REPLAY=<label> to replay cached history")
	}
	root := os.Getenv("KAIRO_REPLAY_DIR")
	if root == "" {
		root = filepath.Join("..", "..", ".cache", "pa-replay")
	}
	var dump *json.Encoder
	if path := os.Getenv("KAIRO_LEVELS_DUMP"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		dump = json.NewEncoder(f)
	}
	daily := loadReplay(t, filepath.Join(root, "1d"))
	sets := map[string][]replaySeries{"1d": daily, "1h": loadReplay(t, filepath.Join(root, "1h"))}
	for _, s := range daily {
		sets["1w"] = append(sets["1w"], resample(s, s.weeks))
		sets["1M"] = append(sets["1M"], resample(s, months(s.dates)))
	}
	type tally struct{ plans, zero, reward, risk, reach int }
	counts := map[string]*tally{}
	for interval, series := range sets {
		c := &tally{}
		counts[interval] = c
		for _, s := range series {
			for cut := atrPeriod + 1; cut < len(s.bars); cut++ {
				win := s.bars[max(0, cut-replayWindow+1) : cut+1]
				structures, plans := detect(win)
				lastClose, a := win[len(win)-1].close, atr(win)[len(win)-1]
				for _, p := range plans {
					c.plans++
					risk := math.Abs(p.Entry - p.Stop)
					if p.Entry <= 0 || p.Stop <= 0 || p.Target <= 0 {
						c.zero++
					}
					if math.Abs(p.Target-p.Entry) < minReward*risk {
						c.reward++
					}
					if risk > maxRisk*a {
						c.risk++
					}
					if math.Abs(p.Entry-lastClose) > maxReach*a {
						c.reach++
					}
					if dump != nil {
						dump.Encode(map[string]any{"sym": s.sym, "interval": interval, "date": s.dates[cut], "kind": structures[0].Kind, "side": p.Side,
							"entry": p.Entry, "stop": p.Stop, "target": p.Target, "close": lastClose, "atr": a})
					}
				}
			}
		}
	}
	for interval, c := range counts {
		t.Logf("%s: %d plans; a level at or below zero %d, reward under minReward×risk %d, risk over maxRisk ATR %d, entry over maxReach ATR from the close %d",
			interval, c.plans, c.zero, c.reward, c.risk, c.reach)
		if c.zero+c.reward+c.risk+c.reach > 0 {
			t.Errorf("%s: plans outside the bounds", interval)
		}
	}
}

func months(dates []string) []string {
	out := make([]string, len(dates))
	for i, d := range dates {
		out[i] = d[:7]
	}
	return out
}

// resample merges the bars sharing a period label into one, dated by its last bar; the newest period may still be
// forming, so it is dropped.
func resample(s replaySeries, period []string) replaySeries {
	out := replaySeries{sym: s.sym}
	for i, b := range s.bars {
		n := len(out.bars)
		if n > 0 && period[i] == period[i-1] {
			o := &out.bars[n-1]
			o.high, o.low, o.close = math.Max(o.high, b.high), math.Min(o.low, b.low), b.close
			out.dates[n-1] = s.dates[i]
			continue
		}
		out.bars = append(out.bars, b)
		out.dates = append(out.dates, s.dates[i])
	}
	out.bars, out.dates = out.bars[:len(out.bars)-1], out.dates[:len(out.dates)-1]
	return out
}
