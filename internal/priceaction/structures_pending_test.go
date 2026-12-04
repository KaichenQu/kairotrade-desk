package priceaction

import "testing"

func appendBar(bars []bar, o, h, l, c float64) []bar {
	return append(bars, bar{"", bars[len(bars)-1].stamp + 86400000, o, h, l, c})
}

// A wick through the entry line that closes back inside moves the entry beyond the poke; a close beyond the line by
// more than containTol means the plan traded, and the structure has ended.
func TestPendingPlanMovesBeyondAPokeAndEndsOnAClose(t *testing.T) {
	bars, _ := zigzag(104, 100, 110, 100.3, 105)
	bars = appendBar(bars, 105, 111, 104.8, 109)
	_, plans := detect(bars)
	if len(plans) != 1 || !samePlan(plans[0], *long(111, 99.5, 111*(1+(110.5-99.5)/110.5))) {
		t.Fatalf("after the poke: %+v", plans)
	}
	bars = appendBar(bars, 109, 112.5, 108.8, 112.2)
	if structures, plans := detect(bars); len(plans) != 0 || len(structures) == 0 || structures[0].Kind != "double_bottom" || !structures[0].Ended {
		t.Fatalf("after the close: %+v %+v", structures, plans)
	}
}
