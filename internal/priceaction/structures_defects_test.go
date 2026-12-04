package priceaction

import (
	"strings"
	"testing"
)

// The reviewer's counterexamples for the four detector defects; each failed before its fix.

// A W after a decline is a double bottom with a long plan, and an M after a rally a double top with a short one: four
// swings are too few for a triangle, which needs three touches on one line and two on the other.
func TestFourSwingWAndMStayDoubles(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		kind   string
		plan   Plan
	}{
		{[]float64{115, 100, 110, 100.3, 105}, "double_bottom", Plan{Side: "long", Entry: 110.5, Stop: 99.5, Target: 121.5}},
		{[]float64{90, 110, 100, 109.8, 106}, "double_top", Plan{Side: "short", Entry: 99.5, Stop: 110.5, Target: 99.5 * 99.5 / 110.5}},
	} {
		bars, _ := zigzag(tc.pivots...)
		structures, plans := detect(bars)
		if len(structures) == 0 || structures[0].Kind != tc.kind || len(plans) != 1 || !samePlan(plans[0], tc.plan) {
			t.Errorf("%v: structures %+v plans %+v", tc.pivots, structures, plans)
		}
	}
}

// A rising channel ending on its third upper touch stays a channel with its long plan; a megaphone with lower lows and
// an accelerating breakout are not three pushes.
func TestThreePushNeedsAConvergingWedge(t *testing.T) {
	bars, _ := zigzag(100, 106, 103, 109, 106, 112, 108.5)
	structures, plans := detect(bars)
	if len(structures) == 0 || structures[0].Kind != "ascending_channel" || len(side(plans, "short")) != 0 {
		t.Errorf("channel: structures %+v plans %+v", structures, plans)
	}
	for _, pivots := range [][]float64{
		{100, 110, 90, 112, 70, 114, 100},   // megaphone
		{100, 110, 105, 115, 110, 140, 130}, // accelerating
	} {
		bars, _ := zigzag(pivots...)
		structures, _ := detect(bars)
		for _, s := range structures {
			if s.Kind == "three_push_up" {
				t.Errorf("%v named three_push_up: %+v", pivots, s)
			}
		}
	}
}

// Flat bars have no range, so no ATR, so no swing and no structure.
func TestFlatBarsGiveNoStructure(t *testing.T) {
	var raw []any
	for i := 0; i < 20; i++ {
		raw = append(raw, map[string]any{"time": float64(1767225600 + i*86400), "open": 100.0, "high": 100.0, "low": 100.0, "close": 100.0})
	}
	out, err := Detect(raw)
	if err != nil || len(out["structures"].([]Structure)) != 0 {
		t.Fatal(out, err)
	}
}

// One bar can end a leg and confirm the next: an up bar that undercuts the low by a cent and rallies past 2×ATR is the
// swing low on that bar, and an up outside bar that flushes below the high by 2×ATR before a new high confirms the old
// high and its own low.
func TestSameBarReversal(t *testing.T) {
	var down []bar
	add := func(bars *[]bar, o, h, l, c float64) {
		*bars = append(*bars, bar{"", float64(1767225600000 + int64(len(*bars))*86400000), o, h, l, c})
	}
	for i := 0; i < 15; i++ {
		p := 200 - float64(i)
		add(&down, p, p+0.2, p-1.2, p-1)
	}
	low := down[14].low - 0.01
	add(&down, 185, 192, low, 191.5)
	sw := swings(down, atr(down))
	if len(sw) == 0 || sw[len(sw)-1] != (swing{15, low, false}) {
		t.Errorf("capitulation bar: swings %+v", sw)
	}

	var up []bar
	for i := 0; i < 15; i++ {
		p := 100 + float64(i)
		add(&up, p, p+1.2, p-0.2, p+1)
	}
	add(&up, 114, 116, 105, 115.5)
	for i := 0; i < 6; i++ {
		p := 115.5 + float64(i)
		add(&up, p, p+1.2, p-0.2, p+1)
	}
	sw = swings(up, atr(up))
	high, flush := false, false
	for _, s := range sw {
		high = high || s == swing{14, up[14].high, true}
		flush = flush || s == swing{15, 105, false}
	}
	if !high || !flush {
		t.Errorf("outside bar: swings %+v", sw)
	}
}

// A channel's stop is a swing of the channel, never a later one, and a channel the closes have already left below gives
// no long plan. The fixtures are the reviewer's: on the old detector the first two gave a channel plan whose stop was a
// swing after the channel, and the last a long plan on a channel the last close had broken.
func TestChannelStopAndBreak(t *testing.T) {
	for _, pivots := range [][]float64{
		{100, 106, 102, 109, 104, 107},
		{100, 105, 101, 106, 99, 104},
		{100, 106, 103, 109, 106, 112, 108.5},
	} {
		bars, _ := zigzag(pivots...)
		structures, plans := detect(bars)
		if len(plans) == 0 || !strings.HasSuffix(structures[0].Kind, "_channel") {
			continue
		}
		inside := false
		for _, a := range structures[0].Anchors {
			inside = inside || a.Price == plans[0].Stop
		}
		if !inside {
			t.Errorf("%v: %s stop %v is not one of its anchors %+v", pivots, structures[0].Kind, plans[0].Stop, structures[0].Anchors)
		}
	}
	bars, _ := zigzag(100, 106, 103, 109, 103)
	if structures, plans := detect(bars); len(side(plans, "long")) != 0 {
		t.Errorf("broken channel: structures %+v plans %+v", structures, plans)
	}
}
