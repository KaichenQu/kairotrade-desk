package priceaction

import "testing"

// brokenTop: a double top (tops 110.5 and 110.3, neckline 99.5) that a fall closes below its neckline, and the fall's
// pivots after it.
var brokenTop = []float64{108, 105, 110, 100, 109.8, 90}

// endBar is the first bar after from whose close is below price by more than containTol×ATR (below is false: above).
func endBar(bars []bar, from int, price float64, below bool) int {
	a := atr(bars)
	for i := from + 1; i < len(bars); i++ {
		if below && bars[i].close < price-containTol*a[i] || !below && bars[i].close > price+containTol*a[i] {
			return i
		}
	}
	return -1
}

// At least two structures: the alive one first, then the newest ended one, marked ended, with its lines running to the
// bar where a close left it and no plan of its own.
func TestEndedStructureFillsTheSecondPlace(t *testing.T) {
	bars, at := zigzag(append(brokenTop, 98, 90.2, 95)...)
	structures, plans := detect(bars)
	if len(structures) != 2 || structures[0].Kind != "double_bottom" || structures[0].Ended || structures[1].Kind != "double_top" || !structures[1].Ended {
		t.Fatalf("structures %+v", structures)
	}
	end := bars[endBar(bars, at[4], 99.5, true)].unix()
	for _, l := range structures[1].Lines {
		if l.To.Time != end {
			t.Errorf("ended line %+v, want it to end at %d", l, end)
		}
	}
	if len(plans) != 1 || plans[0].Side != "long" || plans[0].Entry != 98.5 {
		t.Errorf("plans %+v, want the double bottom's long only", plans)
	}
}

// With no structure alive the two newest ended ones are drawn, and nothing is planned.
func TestNoStructureAliveGivesTheTwoNewestEndedAndNoPlan(t *testing.T) {
	bars, _ := zigzag(append(brokenTop, 98, 90.2, 106)...)
	structures, plans := detect(bars)
	if len(structures) != 2 || !structures[0].Ended || !structures[1].Ended || structures[0].Kind != "double_bottom" || structures[1].Kind != "double_top" {
		t.Fatalf("structures %+v", structures)
	}
	if len(plans) != 0 {
		t.Fatalf("plans %+v", plans)
	}
	bars, _ = zigzag(brokenTop...)
	if structures, plans := detect(bars); len(structures) == 0 || structures[0].Kind != "double_top" || !structures[0].Ended || len(plans) != 0 {
		t.Fatalf("a broken double top alone: structures %+v plans %+v", structures, plans)
	}
}

// Two alive structures fill the places themselves: no ended one is added.
func TestTwoAliveStructuresAddNoEndedOne(t *testing.T) {
	bars, _ := zigzag(100, 110, 104, 110, 106, 116, 111, 119, 114, 122, 117, 121.8, 119)
	structures, _ := detect(bars)
	alive := 0
	for _, s := range structures {
		if s.Ended {
			t.Errorf("ended structure %+v", s)
		} else {
			alive++
		}
	}
	if alive < 2 {
		t.Fatalf("fixture: %d alive", alive)
	}
}
