package priceaction

import (
	"math"
	"slices"
	"testing"
)

// zigzag builds daily bars that walk one price unit per bar through the pivots. Every close sits strictly inside
// its bar: wicks run 0.2 to 0.4 by bar, and each pivot bar reaches 0.5 past its pivot, so it alone holds that high
// or low and the bar after it has a different one. It returns the bars and the index of each pivot's bar.
func zigzag(pivots ...float64) ([]bar, []int) {
	var bars []bar
	at := []int{0}
	price := pivots[0]
	for _, next := range pivots[1:] {
		steps := int(math.Ceil(math.Abs(next - price)))
		step := (next - price) / float64(steps)
		for s := 0; s < steps; s++ {
			o, c := price, price+step
			if s == steps-1 {
				c = next
			}
			i := len(bars)
			stamp := float64(1767225600000 + int64(i)*86400000)
			bars = append(bars, bar{"", stamp, o, math.Max(o, c) + 0.2 + 0.1*float64(i%3), math.Min(o, c) - 0.2 - 0.1*float64((i+1)%3), c})
			price = c
		}
		at = append(at, len(bars)-1)
	}
	for n, i := range at {
		if pivotHigh(pivots, n) {
			bars[i].high = pivots[n] + 0.5
		} else {
			bars[i].low = pivots[n] - 0.5
		}
	}
	return bars, at
}

func pivotHigh(pivots []float64, n int) bool {
	if n == 0 {
		return pivots[1] < pivots[0]
	}
	return pivots[n] > pivots[n-1]
}

// The anchor price of pivot n: half a unit past it, on the pivot bar's wick.
func pivotPrice(pivots []float64, n int) float64 {
	if pivotHigh(pivots, n) {
		return pivots[n] + 0.5
	}
	return pivots[n] - 0.5
}

func anchorsOnBars(t *testing.T, bars []bar, structures []Structure) {
	t.Helper()
	byTime := map[int64]bar{}
	for _, b := range bars {
		byTime[b.unix()] = b
	}
	for _, s := range structures {
		for _, a := range s.Anchors {
			b, ok := byTime[a.Time]
			if !ok || (a.Side == "high" && a.Price != b.high) || (a.Side == "low" && a.Price != b.low) {
				t.Fatalf("%s anchor %+v is not a bar's %s", s.Kind, a, a.Side)
			}
		}
	}
}

func near(x, y float64) bool { return math.Abs(x-y) < 1e-9 }

func long(entry, stop, target float64) *Plan {
	return &Plan{Side: "long", Entry: entry, Stop: stop, Target: target}
}
func short(entry, stop, target float64) *Plan {
	return &Plan{Side: "short", Entry: entry, Stop: stop, Target: target}
}

func side(plans []Plan, name string) []Plan {
	out := []Plan{}
	for _, p := range plans {
		if p.Side == name {
			out = append(out, p)
		}
	}
	return out
}

func samePlan(got, want Plan) bool {
	return got.Side == want.Side && near(got.Entry, want.Entry) && near(got.Stop, want.Stop) && near(got.Target, want.Target)
}

// through is the value at x of the line through (x0, y0) and (x1, y1).
func through(x0 int, y0 float64, x1 int, y1 float64, x int) float64 {
	return y0 + (y1-y0)*float64(x-x0)/float64(x1-x0)
}

// signalBar stretches a third-push bar back toward the reversal by extent, so the confirming leg stays inside it and
// the plan beyond it is still pending: a real setup has a signal bar wide enough that confirmation has not traded it.
func signalBar(bars []bar, i int, extent float64) {
	b := &bars[i]
	if b.close > b.open {
		b.low, b.open = b.high-extent, b.high-extent+0.5
	} else {
		b.high, b.open = b.low+extent, b.low+extent-0.5
	}
}

// The pattern fixtures: pivots, the third-push bar to stretch (pivot number, 0 for none), and the expected kind.
var (
	pushesUp       = []float64{100, 110, 104, 113, 108, 115, 111.6}
	pushesDown     = []float64{120, 110, 116, 107, 112, 105, 108.5}
	symmetric      = []float64{100, 114, 103, 111, 105, 109}
	ascendChannel  = []float64{100, 108, 104, 112, 108, 116, 113}
	descendChannel = []float64{116, 108, 112, 104, 108, 100, 103}
)

func fixture(pivots []float64) ([]bar, []int) {
	bars, at := zigzag(pivots...)
	switch &pivots[0] {
	case &pushesUp[0], &pushesDown[0]:
		signalBar(bars, at[5], 4.5)
	}
	return bars, at
}

func symmetricLines(bars []bar, at []int) (func(int) float64, func(int) float64) {
	return func(x int) float64 { return through(at[1], 114.5, at[3], 111.5, x) }, func(x int) float64 { return through(0, 99.5, at[4], 104.5, x) }
}

func TestStructuresShortSide(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pivots []float64
		kind   string // "" when the structure has died
		plans  func(bars []bar, at []int) []Plan
	}{
		{"three pushes up", pushesUp, "three_push_up", func(bars []bar, at []int) []Plan {
			return []Plan{*short(bars[at[5]].low, 115.5, 107.5)}
		}},
		{"descending triangle", []float64{112, 100, 108, 100.2, 105, 100.1, 103}, "descending_triangle", func(bars []bar, at []int) []Plan {
			last := len(bars) - 1
			lower := func(x int) float64 { return through(at[1], 99.5, at[5], 99.6, x) }
			return []Plan{*short(lower(last), 105.5, lower(last)*99.5/112.5)}
		}},
		{"symmetric triangle gives both sides", symmetric, "symmetric_triangle", func(bars []bar, at []int) []Plan {
			last := len(bars) - 1
			upper, lower := symmetricLines(bars, at)
			// The height runs from the highest high to the lowest low.
			return []Plan{*long(upper(last), 104.5, upper(last)*(1+(114.5-99.5)/114.5)), *short(lower(last), 111.5, lower(last)*99.5/114.5)}
		}},
		{"double top", []float64{108, 105, 110, 100, 109.8, 106}, "double_top", func(bars []bar, at []int) []Plan {
			return []Plan{*short(99.5, 110.5, 99.5*99.5/110.5)}
		}},
		{"descending channel", descendChannel, "descending_channel", func(bars []bar, at []int) []Plan {
			last := len(bars) - 1
			return []Plan{*short(through(0, 116.5, at[4], 108.5, last), 108.5, through(at[1], 107.5, at[5], 99.5, last))}
		}},
		{"double top closed below the cover is gone", []float64{108, 105, 110, 100, 109.8, 87}, "", nil},
		{"descending channel closed above the stop is gone", []float64{116, 108, 112, 104, 108, 100, 110}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bars, at := fixture(tc.pivots)
			structures, plans := detect(bars)
			anchorsOnBars(t, bars, structures)
			if tc.kind == "" {
				for _, s := range structures {
					if s.short != nil {
						t.Fatalf("a dead structure is still drawn: %+v", s)
					}
				}
				if len(plans) != 0 {
					t.Fatalf("plans %+v", plans)
				}
				return
			}
			if len(structures) == 0 || structures[0].Kind != tc.kind || structures[0].short == nil {
				t.Fatalf("structures %+v", structures)
			}
			want := tc.plans(bars, at)
			if len(plans) != len(want) {
				t.Fatalf("plans %+v, want %+v", plans, want)
			}
			for k := range want {
				if !samePlan(plans[k], want[k]) {
					t.Fatalf("plan %d %+v, want %+v", k, plans[k], want[k])
				}
			}
		})
	}
}

func TestStructuresFindEachPatternWithItsAnchorsAndLevels(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pivots  []float64
		kind    string
		anchors []int // pivot numbers of the anchors, oldest first
		plan    func(bars []bar, at []int) *Plan
	}{
		{"three pushes up", pushesUp, "three_push_up", []int{1, 3, 5}, nil},
		{"three pushes down", pushesDown, "three_push_down", []int{1, 3, 5}, func(bars []bar, at []int) *Plan {
			return long(bars[at[5]].high, 104.5, 112.5)
		}},
		{"ascending triangle", []float64{100, 110, 104, 110, 106, 109.5}, "ascending_triangle", []int{0, 1, 2, 3, 4}, func(bars []bar, at []int) *Plan {
			return long(110.5, 105.5, 110.5+110.5-99.5)
		}},
		{"symmetric triangle", symmetric, "symmetric_triangle", []int{0, 1, 2, 3, 4}, func(bars []bar, at []int) *Plan {
			last := len(bars) - 1
			upper, _ := symmetricLines(bars, at)
			return long(upper(last), 104.5, upper(last)*(1+(114.5-99.5)/114.5))
		}},
		{"descending triangle", []float64{112, 100, 108, 100.2, 105, 100.1, 103}, "descending_triangle", []int{0, 1, 2, 3, 4, 5}, nil},
		{"double top", []float64{108, 105, 110, 100, 109.8, 106}, "double_top", []int{2, 3, 4}, nil},
		{"double bottom", []float64{104, 100, 110, 100.3, 105}, "double_bottom", []int{1, 2, 3}, func(bars []bar, at []int) *Plan {
			return long(110.5, 99.5, 110.5+110.5-99.5)
		}},
		{"ascending channel", ascendChannel, "ascending_channel", []int{0, 1, 2, 3, 4, 5}, func(bars []bar, at []int) *Plan {
			last := len(bars) - 1
			return long(through(0, 99.5, at[4], 107.5, last), 107.5, through(at[1], 108.5, at[5], 116.5, last))
		}},
		{"descending channel", descendChannel, "descending_channel", []int{0, 1, 2, 3, 4, 5}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bars, at := fixture(tc.pivots)
			structures, plans := detect(bars)
			anchorsOnBars(t, bars, structures)
			if len(structures) == 0 || structures[0].Kind != tc.kind {
				t.Fatalf("got %+v", structures)
			}
			got := structures[0].Anchors
			if len(got) != len(tc.anchors) {
				t.Fatalf("anchors %+v", got)
			}
			for k, n := range tc.anchors {
				if got[k].Time != bars[at[n]].unix() || got[k].Price != pivotPrice(tc.pivots, n) {
					t.Fatalf("anchor %d is %+v, want pivot %d at bar %d", k, got[k], n, at[n])
				}
			}
			plans = side(plans, "long")
			if tc.plan == nil {
				if len(plans) != 0 {
					t.Fatalf("%s gave plans %+v", tc.kind, plans)
				}
				return
			}
			want := tc.plan(bars, at)
			if len(plans) != 1 || !samePlan(plans[0], *want) {
				t.Fatalf("plans %+v, want %+v", plans, want)
			}
		})
	}
}

// A structure a close has left (past the target, the stop or the entry line) has ended: no alive structure, no plan.
func TestStructuresWithoutAPatternOrPastTheLevels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pivots []float64
	}{
		{"a straight trend has no swings", []float64{100, 140}},
		{"too few bars", []float64{100, 104, 102}},
		{"close above the double-bottom target", []float64{104, 100, 110, 100.3, 123}},
		{"close below the three-push stop", []float64{120, 110, 116, 107, 112, 105, 108, 104}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bars, _ := zigzag(tc.pivots...)
			structures, plans := detect(bars)
			if slices.ContainsFunc(structures, func(s Structure) bool { return !s.Ended }) || len(plans) != 0 {
				t.Fatalf("structures %+v plans %+v", structures, plans)
			}
		})
	}
}

// Each push must clear the one before by pushStep × its own ATR; 0.1 is below that, 1 is above.
func TestPushStepIsMeasuredInATR(t *testing.T) {
	for _, tc := range []struct {
		step float64
		push bool
	}{{0.1, false}, {1, true}} {
		pivots := []float64{100, 110, 103, 110 + tc.step, 106, 110 + 2*tc.step, 107 + 2*tc.step}
		bars, at := zigzag(pivots...)
		signalBar(bars, at[5], 4)
		structures, _ := detect(bars)
		push := false
		for _, s := range structures {
			push = push || s.Kind == "three_push_up"
		}
		if push != tc.push {
			t.Fatalf("step %v: %+v", tc.step, structures)
		}
	}
}

// One bar that sets both the high and the low of the first leg names them by its body: a down bar made its high first.
func TestOutsideBarOrderFollowsItsBody(t *testing.T) {
	for _, down := range []bool{true, false} {
		var bars []bar
		add := func(o, h, l, c float64) {
			bars = append(bars, bar{"", float64(1767225600000 + int64(len(bars))*86400000), o, h, l, c})
		}
		for i := 0; i < 15; i++ {
			add(100, 100.5, 99.5, 100)
		}
		if down {
			add(102, 104, 96, 97)
		} else {
			add(97, 104, 96, 102)
		}
		for i := 0; i < 8; i++ {
			if down {
				add(97+float64(i), 98+float64(i), 96.5+float64(i), 98+float64(i))
			} else {
				add(102-float64(i), 102.5-float64(i), 101-float64(i), 101-float64(i))
			}
		}
		sw := swings(bars, atr(bars))
		if len(sw) < 2 || sw[0].i != 15 || sw[1].i != 15 || sw[0].high != down || sw[1].high == down {
			t.Fatalf("down bar %v: %+v", down, sw)
		}
	}
}

func TestStructuresKeepsTheNewestThree(t *testing.T) {
	bars, _ := zigzag(100, 110, 104, 110, 106, 116, 111, 119, 114, 122, 117, 121.8, 119)
	structures, _ := detect(bars)
	anchorsOnBars(t, bars, structures)
	if len(structures) != 3 {
		t.Fatalf("%+v", structures)
	}
	for k := 1; k < len(structures); k++ {
		a, b := structures[k-1].Anchors, structures[k].Anchors
		if a[len(a)-1].Time < b[len(b)-1].Time {
			t.Fatal("not newest first", structures)
		}
	}
}

// From review: a deep dip short of 2×ATR, then ATR decays and a shallower dip confirms the high. The swing low
// must be the lowest low of the whole leg (182 at bar 17), not the confirming bar's (184 at bar 30).
func TestSwingLowIsTheLowestLowOfTheLeg(t *testing.T) {
	var bars []bar
	add := func(high, low float64) {
		mid := (high + low) / 2
		bars = append(bars, bar{"", float64(1767225600000 + int64(len(bars))*86400000), mid, high, low, mid})
	}
	for i := 0; i < 16; i++ {
		add(155+float64(i)*3, 145+float64(i)*3)
	}
	add(200, 195)
	add(196, 182)
	for k := 0; k < 12; k++ {
		add(186, 185.5)
	}
	add(186, 184)
	for k := 0; k < 30; k++ {
		add(186+float64(k), 185+float64(k))
	}
	sw := swings(bars, atr(bars))
	var high, low *swing
	for k := range sw {
		if sw[k].high && sw[k].price == 200 && k+1 < len(sw) {
			high, low = &sw[k], &sw[k+1]
		}
	}
	if high == nil || low.high || low.i != 17 || low.price != 182 {
		t.Fatalf("swings %+v", sw)
	}
}

func TestDetectRejectsBadBars(t *testing.T) {
	if _, err := Detect([]any{b(1, 100, 101, 99, 100), b(0, 100, 101, 99, 100)}); err == nil {
		t.Fatal("unordered bars accepted")
	}
	out, err := Detect([]any{b(0, 100, 101, 99, 100)})
	if err != nil || len(out["structures"].([]Structure)) != 0 || len(out["plans"].([]Plan)) != 0 {
		t.Fatal(out, err)
	}
}

// A down outside bar that makes the swing high made its low after it, so that low starts the down leg; an up outside
// bar at a swing low is the mirror. The reviewer's probe: bar 20 is high 123 low 116, bar 21 holds above at 117.
func TestOutsideBarAtASwingStartsTheNextLeg(t *testing.T) {
	var up []bar
	add := func(o, h, l, c float64) {
		up = append(up, bar{"", float64(1767225600000 + int64(len(up))*86400000), o, h, l, c})
	}
	p := 100.0
	for i := 0; i < 20; i++ {
		add(p-0.5, p+0.5, p-1, p)
		p++
	}
	add(p+2, p+3, p-4, p-3.5)
	add(p-3, p-2, p-3, p-2.5)
	for k := 0; k < 15; k++ {
		add(p-2+float64(k), p-1+float64(k), p-2.5+float64(k), p-1+float64(k))
	}
	// The mirror: every price reflected through 200, so highs become lows and up bars down bars.
	down := make([]bar, len(up))
	for i, b := range up {
		down[i] = bar{"", b.stamp, 200 - b.open, 200 - b.low, 200 - b.high, 200 - b.close}
	}
	for _, tc := range []struct {
		name  string
		bars  []bar
		high  bool
		price float64
	}{{"down outside bar at a swing high", up, false, 116}, {"up outside bar at a swing low", down, true, 84}} {
		var got *swing
		for _, s := range swings(tc.bars, atr(tc.bars)) {
			if s.high == tc.high && s.i >= 20 {
				got = &s
				break
			}
		}
		if got == nil || got.i != 20 || got.price != tc.price {
			t.Errorf("%s: swing %+v, want bar 20 at %v", tc.name, got, tc.price)
		}
	}
}
