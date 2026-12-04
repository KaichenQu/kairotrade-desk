package priceaction

import (
	"slices"
	"strings"
	"testing"
)

// A double's two extremes may have minor swings between them: the M below has a lower high between its tops and
// takes the lowest low between them as its neckline; the W mirrors it.
func TestDoubleAcrossAMinorSwing(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		kind   string
		want   []float64 // anchor prices
	}{
		{[]float64{110, 104, 107, 100, 109.8, 105}, "double_top", []float64{110.5, 99.5, 110.3}},
		{[]float64{100, 106, 103, 110, 100.2, 105}, "double_bottom", []float64{99.5, 110.5, 99.7}},
	} {
		bars, _ := zigzag(tc.pivots...)
		structures, _ := detect(bars)
		i := slices.IndexFunc(structures, func(s Structure) bool { return s.Kind == tc.kind })
		if i < 0 {
			t.Errorf("%v: %v, want %s", tc.pivots, kinds(structures), tc.kind)
			continue
		}
		var got []float64
		for _, a := range structures[i].Anchors {
			got = append(got, a.Price)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%v: anchors %v, want %v", tc.pivots, got, tc.want)
		}
	}
}

// A channel after a spike against it is a flag: a rising channel whose last high before it stands above its highest
// high by more than its own height is a bear flag, so the long limit at its lower line is not offered and the short
// below that line is, stopped at the channel's newest high and aimed one channel height below the entry as a measured
// move. The falling channel mirrors it.
func TestChannelAfterASpikeIsAFlag(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		kind   string
		plan   func(bars []bar, at []int) Plan
	}{
		{[]float64{150, 100, 108, 104, 112, 108, 116, 113}, "ascending_channel", func(bars []bar, at []int) Plan {
			last := len(bars) - 1
			lower := func(x int) float64 { return through(at[1], 99.5, at[5], 107.5, x) }
			entry := lower(last)
			return *short(entry, 116.5, entry*lower(at[6])/116.5) // measured: the height as a share of the upper line
		}},
		{[]float64{66, 116, 108, 112, 104, 108, 100, 103}, "descending_channel", func(bars []bar, at []int) Plan {
			last := len(bars) - 1
			upper := func(x int) float64 { return through(at[1], 116.5, at[5], 108.5, x) }
			entry := upper(last)
			return *long(entry, 99.5, entry*(1+(upper(at[6])-99.5)/upper(at[6])))
		}},
	} {
		bars, at := zigzag(tc.pivots...)
		structures, plans := detect(bars)
		want := tc.plan(bars, at)
		if len(structures) == 0 || structures[0].Kind != tc.kind || len(plans) != 1 || !samePlan(plans[0], want) || plans[0].Limit {
			t.Errorf("%s: %v plans %+v, want %+v", tc.kind, kinds(structures), plans, want)
		}
	}
}

// The touch and the contraction each have their own tolerance, in ATR: the middle swing of a three-swing side may sit up
// to touchTol inside its line, and a swing on a sloped side may stand up to stepTol further out than the one before.
func TestCoilTolerances(t *testing.T) {
	h := func(i int, p float64) swing { return swing{i, p, true} }
	l := func(i int, p float64) swing { return swing{i, p, false} }
	// Highs falling along 110 to 106 (flat at 108 by bar 10), lows rising along 100 to 100.6: two sloped sides, ATR 1.
	hs := []swing{h(5, 109), h(15, 107)}
	for _, tc := range []struct {
		name   string
		middle float64 // the middle low, at bar 10, where the lower line is at 100.3
		third  float64 // the last low, at bar 20
		coils  bool
	}{
		{"touch just inside", 101.25, 101.6, true},     // 0.95 inside
		{"touch too far inside", 101.35, 101.6, false}, // 1.05 inside
		{"step just inside", 101.2, 100.75, true},      // 0.9 inside, 0.45 lower than the one before
		{"step too far out", 101.2, 100.65, false},     // 0.9 inside, 0.55 lower than the one before
	} {
		ls := []swing{l(0, 100), l(10, tc.middle), l(20, tc.third)}
		up, lo := line{hs[0], hs[1]}, line{ls[0], l(20, 100.6)}
		if got := coil(hs, ls, up, lo, false, false, 1); got != tc.coils {
			t.Errorf("%s: coil %v, want %v", tc.name, got, tc.coils)
		}
	}
}

// A symmetric triangle whose middle low sits under 1 ATR inside its lower line is a triangle; one 1.5 ATR inside is not.
func TestTriangleMiddleSwingWithinAnATR(t *testing.T) {
	for _, tc := range []struct {
		pivots []float64
		want   bool
	}{
		{[]float64{100, 114, 104.5, 111, 105, 109}, true},
		{[]float64{100, 114, 105.5, 111, 105, 109}, false},
	} {
		bars, _ := zigzag(tc.pivots...)
		structures, _ := detect(bars)
		got := slices.ContainsFunc(structures, func(s Structure) bool { return s.Kind == "symmetric_triangle" })
		if got != tc.want {
			t.Errorf("%v: %v, want symmetric_triangle %v", tc.pivots, kinds(structures), tc.want)
		}
	}
}

func kinds(structures []Structure) []string {
	var out []string
	for _, s := range structures {
		out = append(out, s.Kind)
	}
	return out
}

// A triangle coils: on a sloped side no swing is further out than the one before, and the middle swing of a
// three-swing side touches its line. A higher high after a higher low is a bull leg, and a middle low far above a flat
// support is no touch.
func TestTriangleLegsContractAndTouch(t *testing.T) {
	for _, pivots := range [][]float64{
		{120, 100, 110, 104, 115, 112}, // the last high above the one before
		{100, 110, 104, 107, 100, 103}, // the middle low 2.5 ATR above the support
	} {
		bars, _ := zigzag(pivots...)
		structures, _ := detect(bars)
		if slices.ContainsFunc(structures, func(s Structure) bool { return strings.HasSuffix(s.Kind, "_triangle") }) {
			t.Errorf("%v: %v, want no triangle", pivots, kinds(structures))
		}
	}
}
