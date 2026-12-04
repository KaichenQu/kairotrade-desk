package priceaction

import (
	"slices"
	"testing"
)

// Two-line structures carry no fill: the client tints between their lines as drawn, so every line of an alive one runs
// anchor to anchor. Three pushes carry their polygon: the pushes p1, p2, p3, then back along the swings between them.
func TestFillCornersAreTheLinesEndpoints(t *testing.T) {
	ascending := []float64{100, 110, 104, 110, 106, 109.5}
	descending := []float64{112, 100, 108, 100.2, 105, 100.1, 103}
	doubleTop := []float64{108, 105, 110, 100, 109.8, 106}
	doubleBottom := []float64{104, 100, 110, 100.3, 105}
	for _, pivots := range [][]float64{pushesUp, pushesDown, symmetric, ascending, descending, doubleTop, doubleBottom, ascendChannel, descendChannel} {
		bars, at := fixture(pivots)
		structures, _ := detect(bars)
		s := structures[0]
		if s.Ended {
			t.Fatalf("%s: fixture ended", s.Kind)
		}
		pivot := func(n int) Point { return Point{bars[at[n]].unix(), pivotPrice(pivots, n)} }
		if s.Kind == "three_push_up" || s.Kind == "three_push_down" {
			if want := []Point{pivot(1), pivot(3), pivot(5), pivot(4), pivot(2)}; !slices.Equal(s.Fill, want) {
				t.Errorf("%s fill %+v, want %+v", s.Kind, s.Fill, want)
			}
			continue
		}
		if s.Fill != nil {
			t.Errorf("%s fill %+v, want none", s.Kind, s.Fill)
		}
		var times []int64
		for _, a := range s.Anchors {
			times = append(times, a.Time)
		}
		for _, l := range s.Lines {
			if !slices.Contains(times, l.From.Time) || !slices.Contains(times, l.To.Time) {
				t.Errorf("%s line %+v does not run anchor to anchor %v", s.Kind, l, times)
			}
		}
	}
}

// metTriangle: the symmetric triangle fixture, then closes along the middle of its lines until they have met, so no
// close leaves them first.
func metTriangle() []bar {
	bars, at := zigzag(symmetric...)
	upper, lower := symmetricLines(bars, at)
	for len(bars) < 75 {
		i, c := len(bars), bars[len(bars)-1].close
		m := (upper(i) + lower(i)) / 2
		bars = appendBar(bars, c, max(c, m)+0.05, min(c, m)-0.05, m)
	}
	return bars
}

// crosses: segments pq and rs cross at a point inside both.
func crosses(p, q, r, s Point) bool {
	side := func(a, b, c Point) float64 {
		return float64(b.Time-a.Time)*(c.Price-a.Price) - (b.Price-a.Price)*float64(c.Time-a.Time)
	}
	return side(p, q, r)*side(p, q, s) < 0 && side(r, s, p)*side(r, s, q) < 0
}

// A triangle whose lines met ends both of them at the apex, so the polygon between them never crosses itself.
func TestMetTriangleEndsAtOneApex(t *testing.T) {
	structures, _ := detect(metTriangle())
	i := slices.IndexFunc(structures, func(s Structure) bool { return s.Kind == "symmetric_triangle" })
	if i < 0 || !structures[i].Ended {
		t.Fatalf("structures %+v", structures)
	}
	a, b := structures[i].Lines[0], structures[i].Lines[1]
	if a.To.Time != b.To.Time || !near(a.To.Price, b.To.Price) {
		t.Errorf("lines end at %+v and %+v, want one apex", a.To, b.To)
	}
	polygon := []Point{a.From, a.To, b.To, b.From}
	for j := range polygon {
		for k := j + 1; k < len(polygon); k++ {
			if crosses(polygon[j], polygon[(j+1)%4], polygon[k], polygon[(k+1)%4]) {
				t.Errorf("polygon %+v crosses itself: edges %d and %d", polygon, j, k)
			}
		}
	}
}

// An ended structure fills a place only while it ended at most maxEndedAge bars before the last.
func TestEndedStructureAgeBound(t *testing.T) {
	bars, at := zigzag(brokenTop...)
	end := endBar(bars, at[4], 99.5, true)
	for _, tc := range []struct {
		age    int
		listed bool
	}{{maxEndedAge, true}, {maxEndedAge + 1, false}} {
		aged := slices.Clone(bars)
		for len(aged)-1-end < tc.age {
			// Flat bars at the last low confirm no swing.
			aged = appendBar(aged, 89.5, 89.5, 89.5, 89.5)
		}
		structures, _ := detect(aged)
		listed := slices.ContainsFunc(structures, func(s Structure) bool { return s.Kind == "double_top" })
		if listed != tc.listed {
			t.Errorf("ended %d bars ago: listed %v, want %v (%+v)", tc.age, listed, tc.listed, structures)
		}
	}
}

// Bounds that have met at the last bar end a structure even when its last anchor is that bar, as on main.
func TestBoundsMetAtTheLastAnchorEndIt(t *testing.T) {
	bars := level(30)
	last := len(bars) - 1
	if _, ended := ending(bars, atr(bars), last, flat(99.8), flat(100.2)); !ended {
		t.Error("bounds met at the last anchor: alive")
	}
	if _, ended := ending(bars, atr(bars), last, flat(100.2), flat(99.8)); ended {
		t.Error("bounds apart at the last anchor: ended")
	}
}
