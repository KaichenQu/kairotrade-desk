package priceaction

import (
	"math"
	"testing"
)

// The provisional third push was replayed on the tuning split and not shipped (no edge there; see docs/REFERENCE.md),
// so it lives here, where the replay can still run the exact rule it measured.

// provisional is a third push the open leg is making now. After two confirmed pushes and the swing back from the
// second, the leg's extreme so far is the third anchor, on the bar it sits on, once it forms a wedge with them; the
// first bar from it that closes in the reversal half of its range is the signal bar. The plan is a stop entry beyond
// that bar with the stop at the extreme: it moves when the leg makes a new extreme and is gone once the entry trades.
// It is never one of the structures, and it exists only while its plan is pending.
type provisional struct {
	kind    string
	anchors []Anchor // the two confirmed pushes, then the provisional third
	plan    Plan
}

func thirdPush(bars []bar) *provisional {
	if len(bars) < atrPeriod+2 {
		return nil
	}
	a := atr(bars)
	sw := swings(bars, a)
	last := len(bars) - 1
	if len(sw) < 4 {
		return nil
	}
	p1, m1, p2, m2 := sw[len(sw)-4], sw[len(sw)-3], sw[len(sw)-2], sw[len(sw)-1]
	high := !m2.high // the open leg runs away from the last confirmed swing
	d := sign(!high) // +1 for the long after pushes down
	from := m2.i + 1
	if m2.high == highFirst(bars[m2.i]) {
		from = m2.i
	}
	at := extreme(bars, from, last, high)
	p3 := swing{at, bars[at].low, false}
	if high {
		p3 = swing{at, bars[at].high, true}
	}
	if !wedge(a, high, p1, m1, p2, m2, p3) {
		return nil
	}
	wick := func(b bar) float64 {
		if d > 0 {
			return b.high
		}
		return b.low
	}
	for k := at; k <= last; k++ {
		b := bars[k]
		if b.high <= b.low || d*(b.close-(b.high+b.low)/2) < 0 {
			continue
		}
		// The signal bar: entry beyond it, unless a later bar has already traded it.
		p := Plan{Side: "long", Entry: wick(b), Stop: p3.price, Target: m2.price, line: flat(wick(b))}
		if d < 0 {
			p.Side = "short"
		}
		for i := k + 1; i <= last; i++ {
			if d*(wick(bars[i])-p.Entry) > 0 {
				return nil
			}
		}
		c := bars[last].close
		if d*(c-p.Entry) >= 0 || math.Abs(p.Entry-p.Stop) < minRisk*a[last] || !p.usable(c) {
			return nil
		}
		out := &provisional{kind: "three_push_down", plan: p}
		if high {
			out.kind = "three_push_up"
		}
		for _, w := range []swing{p1, p2, p3} {
			side := "low"
			if w.high {
				side = "high"
			}
			out.anchors = append(out.anchors, Anchor{bars[w.i].unix(), w.price, side})
		}
		return out
	}
	return nil
}

func TestProvisionalThirdPush(t *testing.T) {
	base := func() []bar {
		bars, _ := zigzag(120, 110, 116, 107, 112, 104.8)
		return bars
	}
	bars := appendBar(base(), 104.9, 105.8, 104.5, 105.6)
	p := thirdPush(bars)
	if p == nil || p.kind != "three_push_down" || !samePlan(p.plan, *long(105.8, 104.3, 112.5)) || len(p.anchors) != 3 ||
		p.anchors[0].Price != 109.5 || p.anchors[1].Price != 106.5 || p.anchors[2].Price != 104.3 {
		t.Fatalf("signal bar: %+v", p)
	}
	if p := thirdPush(base()); p != nil {
		t.Fatalf("no signal bar yet: %+v", p)
	}
	if p := thirdPush(appendBar(bars, 105.6, 106, 105.2, 105.5)); p != nil {
		t.Fatalf("entry traded: %+v", p)
	}
	// A new extreme moves the third anchor; its own strong close is the new signal bar.
	moved := thirdPush(appendBar(bars, 105.5, 105.6, 103.9, 105.4))
	if moved == nil || moved.anchors[2].Price != 103.9 || !samePlan(moved.plan, *long(105.6, 103.9, 112.5)) {
		t.Fatalf("new extreme: %+v", moved)
	}
	fast, _ := zigzag(120, 110, 116, 107, 112, 100)
	if p := thirdPush(appendBar(fast, 100.1, 101, 99.7, 100.8)); p != nil {
		t.Fatalf("an accelerating third push is no wedge: %+v", p)
	}
}
