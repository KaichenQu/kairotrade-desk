package priceaction

import (
	"slices"
	"testing"
)

// A run of pushes is drawn whole: the longest window of three to five pushes ending at the run's last push in which
// every step passes the push tests and every swing a push starts from moves the way the pushes do. A longer run is a
// channel and gives nothing; so does a run whose last three fail.
func TestPushesCountTheWholeRun(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pivots []float64
		pushes int // 0: no three push down
	}{
		{"three", []float64{120, 107, 116, 105, 112, 103.5, 106.5}, 3},
		{"four", []float64{124, 110, 120, 107, 116, 105, 112, 103.5, 106.5}, 4},
		{"five", []float64{128, 113, 124, 110, 120, 107, 116, 105, 112, 103.5, 106.5}, 5},
		{"six is a channel", []float64{132, 116, 128, 113, 124, 110, 120, 107, 116, 105, 112, 103.5, 106.5}, 0},
		{"four with m1 out of line", []float64{124, 110, 117, 107, 118, 105, 112, 103.5, 106.5}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bars, at := zigzag(tc.pivots...)
			structures, _ := detect(bars)
			i := slices.IndexFunc(structures, func(s Structure) bool { return s.Kind == "three_push_down" })
			if tc.pushes == 0 {
				if i >= 0 {
					t.Fatalf("structures %+v, want no three_push_down", structures)
				}
				return
			}
			if i < 0 {
				t.Fatalf("structures %+v, want three_push_down", structures)
			}
			s := structures[i]
			n := len(tc.pivots)
			pivot := func(k int) Point { return Point{bars[at[k]].unix(), pivotPrice(tc.pivots, k)} }
			var legs []Line
			var anchors []Anchor
			for k := n - 2*tc.pushes - 1; k < n-1; k += 2 {
				legs = append(legs, Line{pivot(k), pivot(k + 1)})
				anchors = append(anchors, Anchor{bars[at[k+1]].unix(), pivotPrice(tc.pivots, k+1), "low"})
			}
			if !slices.Equal(s.Legs, legs) || !slices.Equal(s.Anchors, anchors) || len(s.Lines) != tc.pushes-1 ||
				len(s.Fill) != 2*tc.pushes-1 {
				t.Fatalf("legs %+v anchors %+v lines %d fill %d, want %d pushes from pivot %d", s.Legs, s.Anchors, len(s.Lines),
					len(s.Fill), tc.pushes, n-2*tc.pushes-1)
			}
		})
	}
}

// Plans come from the last push and the swing before it, so four or five pushes plan as the last three do.
func TestPushesPlanAsTheLastThree(t *testing.T) {
	var want []Plan
	for _, pivots := range [][]float64{
		{120, 107, 116, 105, 112, 103.5, 106.5},
		{124, 110, 120, 107, 116, 105, 112, 103.5, 106.5},
		{128, 113, 124, 110, 120, 107, 116, 105, 112, 103.5, 106.5},
	} {
		bars, at := zigzag(pivots...)
		signalBar(bars, at[len(at)-2], 4.5)
		_, plans := detect(bars)
		if len(plans) != 1 || !samePlan(plans[0], *long(bars[at[len(at)-2]].high, 103, 112.5)) {
			t.Fatalf("%v: plans %+v", pivots, plans)
		}
		if want != nil && !samePlan(plans[0], want[0]) {
			t.Fatalf("%v: plans %+v, want %+v", pivots, plans, want)
		}
		want = plans
	}
}
