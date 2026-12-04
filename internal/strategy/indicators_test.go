package strategy

import (
	"math"
	"testing"
)

func sameNumber(t *testing.T, got, want float64) {
	t.Helper()
	if math.IsNaN(want) {
		if !math.IsNaN(got) {
			t.Fatalf("got %v want na", got)
		}
		return
	}
	if math.IsNaN(got) || math.Abs(got-want) > 1e-10 {
		t.Fatalf("got %.15g want %.15g", got, want)
	}
}
func TestIndicatorSeedsAndNA(t *testing.T) {
	na := math.NaN()
	tests := []struct {
		name        string
		input, want []float64
		length      int
	}{
		{"ema", []float64{na, 2, 4, na, 8}, []float64{na, 2, 3, 3, 5.5}, 3},
		{"rma", []float64{na, 2, 4, na, 6, 8}, []float64{na, na, na, na, 4, 16.0 / 3}, 3},
		{"sma", []float64{na, 2, 4, na, 6, 8}, []float64{na, na, na, na, 4, 6}, 3},
		{"highest", []float64{na, 2, 4, na, 1, na, na}, []float64{na, 2, 4, 4, 1, 1, na}, 2},
		{"lowest", []float64{na, 2, 4, na, 1, na, na}, []float64{na, 2, 2, 4, 1, 1, na}, 2},
		{"rsi", []float64{na, 1, 2, na, 1, 3, na}, []float64{na, na, na, na, 50, 100 - 100.0/6, 100 - 100.0/6}, 2},
		{"rsi", []float64{1, 2, 3, 4}, []float64{na, na, 100, 100}, 2},
		{"rsi", []float64{4, 3, 2, 1}, []float64{na, na, 0, 0}, 2},
		{"rsi", []float64{2, 2, 2, 2}, []float64{na, na, na, na}, 2},
		{"ema", []float64{2, na, 4}, []float64{2, 2, 4}, 1},
		{"rma", []float64{2, na, 4}, []float64{2, 2, 4}, 1},
	}
	for i, tt := range tests {
		t.Run(tt.name+string(rune('A'+i)), func(t *testing.T) {
			var avg average
			var win window
			var rsi relativeStrength
			for j, x := range tt.input {
				var got float64
				switch tt.name {
				case "ema", "rma":
					got = avg.next(x, tt.length, tt.name == "ema")
				case "sma", "highest", "lowest":
					got = win.next(x, tt.length, tt.name)
				case "rsi":
					got = rsi.next(x, tt.length)
				}
				sameNumber(t, got, tt.want[j])
			}
		})
	}
}
func TestATRTrueRangeAndSeed(t *testing.T) {
	bars := []Bar{{High: 12, Low: 8, Close: 10}, {High: 15, Low: 12, Close: 14}, {High: 14, Low: 13, Close: 13}, {High: 10, Low: 8, Close: 9}}
	var avg average
	want := []float64{math.NaN(), 4.5, 2.75, 3.875}
	for i, b := range bars {
		var previous *Bar
		if i > 0 {
			previous = &bars[i-1]
		}
		sameNumber(t, avg.next(trueRange(b, previous), 2, false), want[i])
	}
}
func TestWilliamsFlatRange(t *testing.T) {
	d := CoreV2()
	bars := makeBars(20)
	for i := range bars {
		bars[i].Open = 100
		bars[i].High = 100
		bars[i].Low = 100
		bars[i].Close = 100
	}
	r, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	if r.Series["wr"] != float64(-50) {
		t.Fatalf("flat Williams %%R: %v", r.Series["wr"])
	}
}

func TestMonotonicDequeMatchesNaiveWindows(t *testing.T) {
	for _, op := range []string{"highest", "lowest"} {
		for _, length := range []int{1, 2, 17, 1000} {
			var w window
			samples := []float64{}
			for i := range 5000 {
				x := float64((i * 337) % 7919)
				if i%23 < 4 {
					x = math.NaN()
				}
				samples = append(samples, x)
				want := math.NaN()
				for _, v := range samples[max(0, len(samples)-length):] {
					if !math.IsNaN(v) && (math.IsNaN(want) || (op == "highest" && v > want) || (op == "lowest" && v < want)) {
						want = v
					}
				}
				sameNumber(t, w.next(x, length, op), want)
			}
		}
	}
}
