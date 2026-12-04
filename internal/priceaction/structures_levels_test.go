package priceaction

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A fall is bounded by zero, so a short measured move is a fraction of price: a pattern taller than its entry price
// still gives a target above zero, entry × (lower ÷ upper) where the height is measured. The plan itself is refused by
// the bounds here (its reward is under half its risk and its stop many ATR away), so the setup's target is read.
func TestTallPatternShortTargetStaysAboveZero(t *testing.T) {
	t.Run("double top", func(t *testing.T) {
		bars, _ := zigzag(200, 230, 100, 229.8, 180)
		structures, _ := detect(bars)
		if len(structures) == 0 || structures[0].Kind != "double_top" {
			t.Fatalf("structures %+v", structures)
		}
		if got, want := structures[0].short.target(99.5), 99.5*99.5/230.5; !near(got, want) {
			t.Fatalf("target %v, want %v", got, want)
		}
	})
	t.Run("descending triangle", func(t *testing.T) {
		bars, at := zigzag(250, 100, 187, 100.2, 150, 100.1, 120) // the middle high on the upper line
		structures, _ := detect(bars)
		if len(structures) == 0 || structures[0].Kind != "descending_triangle" {
			t.Fatalf("structures %+v", structures)
		}
		last := len(bars) - 1
		lower := func(x int) float64 { return through(at[1], 99.5, at[5], 99.6, x) }
		if got, want := structures[0].short.target(lower(last)), lower(last)*99.5/250.5; !near(got, want) {
			t.Fatalf("target %v, want %v", got, want)
		}
	})
}

// A descending channel's lower line, extrapolated on a steep fall near zero, crosses below it at the last bar: the
// channel is drawn, and its short, whose target would be that negative value, is not offered.
func TestPlanWithALevelAtOrBelowZeroIsNotOffered(t *testing.T) {
	bars, at := zigzag(17, 9, 13, 5, 9, 1, 4)
	if lower := through(at[1], 8.5, at[5], 0.5, len(bars)-1); lower >= 0 {
		t.Fatalf("fixture: the lower line ends at %v, above zero", lower)
	}
	structures, plans := detect(bars)
	if len(structures) == 0 || structures[0].Kind != "descending_channel" || len(plans) != 0 {
		t.Fatalf("structures %+v plans %+v", structures, plans)
	}
	for _, p := range []Plan{
		{Side: "short", Entry: 5, Stop: 10, Target: 0},
		{Side: "long", Entry: 5, Stop: -1, Target: 10},
	} {
		if p.usable(6) {
			t.Errorf("%+v is usable", p)
		}
	}
}

// Both sides project the height as a share of the upper price: a long entry on a symmetric triangle's falling upper
// line, below the highest high the height is measured from, moves up by that share of its own price, less than the full
// height.
func TestSymmetricTriangleLongTargetIsAShareOfPrice(t *testing.T) {
	bars, at := fixture(symmetric)
	_, plans := detect(bars)
	last := len(bars) - 1
	upper, _ := symmetricLines(bars, at)
	want := Plan{Side: "long", Entry: upper(last), Stop: 104.5, Target: upper(last) * (1 + (114.5-99.5)/114.5)}
	if got := side(plans, "long"); len(got) != 1 || !samePlan(got[0], want) {
		t.Fatalf("plans %+v, want %+v", plans, want)
	}
}

// ramp gives n bars along a line falling one unit a bar from 120, each closing 3 under it with a range of one unit,
// so the closes never leave below a line through them and ATR is about 1.5.
func ramp(n int) ([]bar, line) {
	l := line{swing{0, 120, true}, swing{10, 110, true}}
	var bars []bar
	for i := 0; i < n; i++ {
		c := l.at(i) - 3
		bars = append(bars, bar{"", float64(1767225600000 + int64(i)*86400000), c + 0.25, c + 0.5, c - 0.5, c})
	}
	return bars, l
}

// A poke beyond a sloping line moves a stop entry by how far it went past the line at its own bar, and the entry
// follows the line from there: a long entry 0.4 above the line at the last bar, not the poke's price.
func TestMovedEntryFollowsItsLine(t *testing.T) {
	bars, l := ramp(30)
	bars[2].high = l.at(2) + 0.4
	last := len(bars) - 1
	s := &setup{entry: l, stop: 85, target: func(float64) float64 { return 100 }}
	p := s.plan(bars, atr(bars), 0, true)
	want := Plan{Side: "long", Entry: l.at(last) + 0.4, Stop: 85, Target: 100}
	if p == nil || !samePlan(*p, want) || !p.moved {
		t.Fatalf("plan %+v, want %+v moved", p, want)
	}
}

// Bars of range 1 around 100, so ATR is 1 and the last close is 100.
func level(n int) []bar {
	var bars []bar
	for i := 0; i < n; i++ {
		bars = append(bars, bar{"", float64(1767225600000 + int64(i)*86400000), 100, 100.5, 99.5, 100})
	}
	return bars
}

// A plan is offered only with its reward at least minReward of its risk, its stop at most maxRisk ATR from the entry
// and its entry at most maxReach ATR from the last close; just inside each bound it still is.
func TestPlanBounds(t *testing.T) {
	bars := level(30)
	a := atr(bars)
	for _, tc := range []struct {
		name                string
		entry, stop, target float64
		offered             bool
	}{
		{"reward under half the risk", 99, 101, 98.1, false},
		{"reward just over half the risk", 99, 101, 97.99, true},
		{"risk over 8 ATR", 99, 107.1, 90, false},
		{"risk just under 8 ATR", 99, 106.9, 90, true},
		{"entry over 6 ATR from the close", 93.9, 101, 88, false},
		{"entry just under 6 ATR from the close", 94.1, 101, 88, true},
	} {
		target := tc.target
		s := &setup{entry: flat(tc.entry), stop: tc.stop, target: func(float64) float64 { return target }}
		if p := s.plan(bars, a, 0, false); (p != nil) != tc.offered {
			t.Errorf("%s: plan %+v, offered %v", tc.name, p, tc.offered)
		}
	}
}

// A channel's limit entry fills when price reaches its line: after a wick to the line since the last anchor the order is
// on, and no second entry is quoted. Ascending: a low 0.6 under the lower line that closes back above. Descending: a
// high 0.4 over the upper line that closes back under.
func TestChannelLimitEntryFilledIsNotQuotedAgain(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		kind   string
		poke   func(bars []bar, at []int) []bar
	}{
		{ascendChannel, "ascending_channel", func(bars []bar, at []int) []bar {
			n := len(bars)
			lower := through(0, 99.5, at[4], 107.5, n)
			return appendBar(bars, lower+1, lower+1.4, lower-0.6, lower+1.2)
		}},
		{descendChannel, "descending_channel", func(bars []bar, at []int) []bar {
			n := len(bars)
			upper := func(x int) float64 { return through(0, 116.5, at[4], 108.5, x) }
			bars = appendBar(bars, 103, upper(n)+0.4, 102.8, 103.5)
			for i := n + 1; i <= n+3; i++ {
				c := upper(i) - 0.6
				bars = appendBar(bars, c, c+0.4, c-0.4, c)
			}
			return bars
		}},
	} {
		bars, at := fixture(tc.pivots)
		if _, plans := detect(bars); len(plans) != 1 {
			t.Fatalf("%s before the touch: plans %+v, want one", tc.kind, plans)
		}
		structures, plans := detect(tc.poke(bars, at))
		if len(structures) == 0 || structures[0].Kind != tc.kind || len(plans) != 0 {
			t.Errorf("%s after the touch: structures %v plans %+v, want the channel and no plan", tc.kind, kinds(structures), plans)
		}
	}
}

// A limit entry cannot fill before its channel exists: the bars lifting off a last anchor on the entry's line, up to
// the bar that confirmed that anchor as a swing, are the touch the channel is drawn from, not a fill.
func TestChannelLimitEntryIgnoresTheBarsBeforeItsChannel(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		kind   string
	}{
		{[]float64{100, 108, 104, 112, 108, 116, 112, 117}, "ascending_channel"},
		{[]float64{116, 108, 112, 104, 108, 100, 104, 99}, "descending_channel"},
	} {
		bars, _ := zigzag(tc.pivots...)
		structures, plans := detect(bars)
		if len(structures) == 0 || structures[0].Kind != tc.kind || structures[0].Ended || len(plans) != 1 || !plans[0].Limit {
			t.Errorf("%s: %v plans %+v, want its limit plan", tc.kind, kinds(structures), plans)
		}
	}
}

// The answer says which entries are limit orders, so the desk names them: a channel's entry is one, a double's is not.
func TestPlanSaysLimit(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		limit  bool
	}{{ascendChannel, true}, {[]float64{104, 100, 110, 100.3, 105}, false}} {
		bars, _ := fixture(tc.pivots)
		_, plans := detect(bars)
		raw, err := json.Marshal(plans)
		if err != nil || len(plans) != 1 || !strings.Contains(string(raw), fmt.Sprintf(`"limit":%v`, tc.limit)) {
			t.Errorf("%v: plans %s, want limit %v", tc.pivots, raw, tc.limit)
		}
	}
}
