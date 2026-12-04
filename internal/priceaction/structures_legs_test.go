package priceaction

import (
	"slices"
	"testing"
)

// Three pushes carry one leg per push, from the swing before it to the push, so the client draws each push as an
// arrow; the two-line kinds carry none.
func TestThreePushLegsRunFromTheSwingBefore(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		kind   string
	}{{pushesUp, "three_push_up"}, {pushesDown, "three_push_down"}} {
		bars, at := fixture(tc.pivots)
		structures, _ := detect(bars)
		if len(structures) == 0 || structures[0].Kind != tc.kind {
			t.Fatalf("want %s first, got %+v", tc.kind, structures)
		}
		s := structures[0]
		pivot := func(n int) Point { return Point{bars[at[n]].unix(), pivotPrice(tc.pivots, n)} }
		want := []Line{{pivot(0), pivot(1)}, {pivot(2), pivot(3)}, {pivot(4), pivot(5)}}
		if !slices.Equal(s.Legs, want) {
			t.Errorf("%s legs %+v, want %+v", s.Kind, s.Legs, want)
		}
		for k, leg := range s.Legs {
			if a := s.Anchors[k]; leg.To != (Point{a.Time, a.Price}) {
				t.Errorf("%s leg %d ends at %+v, not at push %+v", s.Kind, k, leg.To, a)
			}
		}
	}
	for _, tc := range []struct {
		pivots []float64
		kind   string
	}{
		{symmetric, "symmetric_triangle"},
		{ascendChannel, "ascending_channel"},
		{descendChannel, "descending_channel"},
		{[]float64{108, 105, 110, 100, 109.8, 106}, "double_top"},
		{[]float64{104, 100, 110, 100.3, 105}, "double_bottom"},
	} {
		bars, _ := fixture(tc.pivots)
		structures, _ := detect(bars)
		if len(structures) == 0 || structures[0].Kind != tc.kind {
			t.Fatalf("want %s first, got %+v", tc.kind, structures)
		}
		for _, s := range structures {
			if s.Legs != nil {
				t.Errorf("%s legs %+v, want none", s.Kind, s.Legs)
			}
		}
	}
}

// The zigzag's first swing has no swing before it, so its push cannot be judged and is not offered: on bar 1 the
// extreme of the bar before it lies beyond the swing after it, and on bar 0 there is no bar before it.
func TestFirstSwingPushIsNotOffered(t *testing.T) {
	for _, pivots := range [][]float64{
		{108, 110, 104, 113, 108, 115, 111.6}, // p1 is the first swing, on bar 1
		{110, 104, 113, 108, 115, 111.6},      // p1 is the first swing, on bar 0
	} {
		bars, at := zigzag(pivots...)
		signalBar(bars, at[len(at)-2], 4.5)
		structures, _ := detect(bars)
		if slices.ContainsFunc(structures, func(s Structure) bool { return s.Kind == "three_push_up" }) {
			t.Errorf("%v: structures %+v, want no three_push_up", pivots, structures)
		}
	}
}

// A three push counts only when the swing its first push starts from and the swings between the pushes move the way
// the pushes do. A pullback inside an uptrend followed by a new high is no first push down: the fall began at that
// high and has two pushes. The mirror holds for pushes up.
func TestThreePushFirstPushStartsBeyondTheSwingAfterIt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pivots []float64
		kind   string
		want   bool
	}{
		{"lower highs", pushesDown, "three_push_down", true},
		{"new high after the first push", []float64{120, 110, 123, 107, 112, 105, 108.5}, "three_push_down", false},
		{"higher lows", pushesUp, "three_push_up", true},
		{"new low after the first push", []float64{100, 110, 97, 113, 108, 115, 111.6}, "three_push_up", false},
		// Five lower lows whose last three fail only this test while the first three pass every test: a run offers its
		// last three pushes or none.
		{"no earlier triple", []float64{130, 120, 127, 116, 122, 113, 123, 110, 118, 108, 112}, "three_push_down", false},
	} {
		bars, _ := fixture(tc.pivots)
		structures, _ := detect(bars)
		i := slices.IndexFunc(structures, func(s Structure) bool { return s.Kind == tc.kind })
		if (i >= 0) != tc.want {
			t.Errorf("%s: structures %+v, want %s %v", tc.name, structures, tc.kind, tc.want)
			continue
		}
		if tc.want && len(structures[i].Legs) != 3 {
			t.Errorf("%s: legs %+v, want 3", tc.name, structures[i].Legs)
		}
	}
}
