package priceaction

import (
	"math"
	"sort"

	"kairotrade/internal/core"
)

// Swings come from an ATR zigzag over real highs and lows: the highest high since the last swing low becomes a
// swing high once a later bar's low is swingReversal×ATR below it (and the mirror for lows). Every anchor is
// therefore a bar's high or low, and the still-open last leg is never an anchor. Every tolerance below is a
// multiple of Wilder ATR(14): at the current bar for the zigzag, at the later swing for a push step (each push
// against its own volatility, TestPushStepIsMeasuredInATR), at a structure's last anchor for the shape rules, and at
// the last bar for a plan's bounds (minRisk, maxRisk, maxReach).
const (
	atrPeriod     = 14
	swingReversal = 2.0  // a leg this long confirms the extreme before it
	pushStep      = 0.1  // each push beyond the one before by at least this
	equalTol      = 0.5  // two tops (or bottoms) this close are equal
	flatTol       = 0.5  // a line that moves less than this across its structure is horizontal
	parallelTol   = 0.75 // channel lines whose distance changes less than this are parallel
	containTol    = 0.5  // an inner swing may cross a boundary line by this much
	touchTol      = 1.0  // the middle swing of a triangle's three-swing side lies at most this far inside its line
	stepTol       = 0.5  // on a triangle's sloped side no swing stands further out than the one before by more than this
	convergeMin   = 1.0  // a triangle narrows by at least this much
	wedgeStep     = 1.25 // a push no larger than this times the push before
	wedgeNarrow   = 0.75 // the leg into a third push is shorter than the leg into the second by more than this
	maxPushes     = 5    // a longer run of pushes is a channel
	doubleReach   = 4    // a double's two extremes lie at most this many swings of their side apart
	minRisk       = 0.5  // a plan risking less than this is not offered
	maxRisk       = 8.0  // nor one whose stop is further than this from its entry
	maxReach      = 6.0  // nor one whose entry is further than this from the last close
	minReward     = 0.5  // nor one whose reward is less than this share of its risk (a ratio, not ATR)
	maxStructures = 3
	minStructures = 2  // while fewer are alive, ended structures fill the list up to this many
	maxEndedAge   = 60 // and only those that ended within this many bars of the last
)

// Detect reads the bars without a model: the newest structures in them and the plans of the newest one, long and
// short. The caller passes closed bars only.
func Detect(raw []any) (map[string]any, error) {
	bars, valid := readBars(raw)
	if !valid {
		return nil, core.Copy("K 线价格无效、时间重复或未按时间递增。", "Bar prices must be valid and times must increase without duplicates.")
	}
	structures, plans := detect(bars)
	return map[string]any{"structures": structures, "plans": plans}, nil
}

type Point struct {
	Time  int64   `json:"time"`
	Price float64 `json:"price"`
}
type Anchor struct {
	Time  int64   `json:"time"`
	Price float64 `json:"price"`
	Side  string  `json:"side"`
}
type Line struct {
	From Point `json:"from"`
	To   Point `json:"to"`
}
type Structure struct {
	Kind    string   `json:"kind"`
	Anchors []Anchor `json:"anchors"`
	Lines   []Line   `json:"lines"`
	// Ended: a close left the structure's bounds, or its bounds met. An ended structure's two boundary lines run to
	// where it ended; three pushes keep theirs at the last push.
	Ended bool `json:"ended"`
	// Fill is the polygon the client tints for three pushes: the pushes, then back along the swings between them. The
	// client tints the other kinds between their two lines as drawn.
	Fill []Point `json:"fill,omitempty"`
	// Legs are three pushes' pushes, each from the swing before it to the push, which the client draws as arrows; the
	// two-line kinds carry none.
	Legs   []Line `json:"legs,omitempty"`
	end    int    // the bar an ended structure ended in
	swings []swing
	rank   int
	long   *setup
	short  *setup
}

// Plan is a setup of the newest structure; Target is the sell for a long and the cover for a short. Limit and the
// unexported fields say how it is entered: on line, by a limit order back at it or a stop beyond it, a stop entry
// following the line at the deepest poke's excess beyond it when moved.
type Plan struct {
	Side   string  `json:"side"`
	Entry  float64 `json:"entry"`
	Stop   float64 `json:"stop"`
	Target float64 `json:"target"`
	// Limit: the entry is a limit order back at the line (a channel's); otherwise a stop entry beyond it.
	Limit bool `json:"limit"`
	line  line
	moved bool
}

// sign is +1 for a long and -1 for a short, so one comparison serves both sides.
func sign(long bool) float64 {
	if long {
		return 1
	}
	return -1
}

// usable: stop, entry and target above zero and in order, and the last close not already past the stop or the target.
// An extrapolated channel line can cross zero on a steep fall.
func (p *Plan) usable(lastClose float64) bool {
	d := sign(p.Side == "long")
	return min(p.Entry, p.Stop, p.Target) > 0 && d*(p.Entry-p.Stop) > 0 && d*(p.Target-p.Entry) > 0 && d*(lastClose-p.Stop) >= 0 && d*(p.Target-lastClose) >= 0
}

// measured is the target of a measured move as a fraction of price, since a fall is bounded by zero: the pattern's
// height from upper down to lower is the share 1 − lower/upper of upper, and the target lies that share of the entry
// above it for a long and below it for a short.
func measured(lower, upper float64, long bool) func(entry float64) float64 {
	share := sign(long) * (upper - lower) / upper
	return func(entry float64) float64 { return entry * (1 + share) }
}

// setup is one side of a structure's trade: an entry on a line, crossed by a stop entry beyond it or, for a limit
// entry, by price coming back to it; a fixed stop; and a target measured from the entry.
type setup struct {
	entry  line
	limit  bool
	open   int // a limit entry's order exists from the bar after this one, the bar that confirmed its structure's last anchor
	stop   float64
	target func(entry float64) float64
}

// plan is the setup's plan while it is still pending at the last closed bar, nil once it has traded or cannot be
// taken. Each bar after the structure's last anchor is checked against the entry line's own value at that bar: a close
// beyond it by more than containTol has traded it; for a stop entry a wick through it without such a close moves the
// entry beyond the line by the deepest poke's excess, and a limit entry has filled once a wick reaches its line after
// the bar that confirmed the last anchor. A pending plan has the last close short of its entry, risks between minRisk
// and maxRisk×ATR, has its entry within maxReach×ATR of the last close, and a reward of at least minReward×risk.
func (s *setup) plan(bars []bar, a []float64, from int, long bool) *Plan {
	if s == nil {
		return nil
	}
	last := len(bars) - 1
	d := sign(long != s.limit) // +1 when the entry is crossed going up
	if exit(bars, a, s.entry, from, d) < len(bars) {
		return nil
	}
	excess := 0.0
	for i := from + 1; i <= last; i++ {
		wick := bars[i].high
		if d < 0 {
			wick = bars[i].low
		}
		if s.limit {
			// A limit entry fills on the touch: the order is on, and a second entry is not quoted. Up to the bar that
			// confirmed the last anchor the structure did not exist yet, so a touch there is the line being drawn.
			if i > s.open && d*(wick-s.entry.at(i)) >= 0 {
				return nil
			}
			continue
		}
		excess = math.Max(excess, d*(wick-s.entry.at(i)))
	}
	entry := s.entry.at(last) + d*excess
	side := "short"
	if long {
		side = "long"
	}
	p := &Plan{Side: side, Entry: entry, Stop: s.stop, Target: s.target(entry), line: s.entry, Limit: s.limit, moved: excess > 0}
	c := bars[last].close
	risk := math.Abs(entry - s.stop)
	if d*(c-entry) >= 0 || risk < minRisk*a[last] || risk > maxRisk*a[last] || math.Abs(entry-c) > maxReach*a[last] ||
		math.Abs(p.Target-entry) < minReward*risk || !p.usable(c) {
		return nil
	}
	return p
}

// exit is the first bar after from whose close has left line l on side d (+1 above, -1 below) by more than
// containTol×ATR, len(bars) when none has.
func exit(bars []bar, a []float64, l line, from int, d float64) int {
	for i := from + 1; i < len(bars); i++ {
		if d*(bars[i].close-l.at(i)) > containTol*a[i] {
			return i
		}
	}
	return len(bars)
}

// ending is where a structure whose last anchor is bar from stopped being alive, in bar-index space: the first close
// beyond upper or lower by more than containTol×ATR, or the point where the two bounds meet if that comes first.
// ended is main's test: such a close, or bounds met by the last bar.
func ending(bars []bar, a []float64, from int, upper, lower line) (x float64, ended bool) {
	last := len(bars) - 1
	x = float64(min(exit(bars, a, upper, from, 1), exit(bars, a, lower, from, -1)))
	if gap := upper.at(last) - lower.at(last); gap <= 0 {
		// The gap between two straight bounds changes linearly, so they meet that share of the way to the last bar.
		meet := float64(from)
		if g := upper.at(from) - lower.at(from); g > 0 {
			meet += g / (g - gap) * float64(last-from)
		}
		x = min(x, meet)
	}
	return x, x <= float64(last)
}

type swing struct {
	i     int
	price float64
	high  bool
}

// line runs through two swings in bar-index space, so session gaps do not bend it.
type line struct{ a, b swing }

func (l line) at(i int) float64 { return l.atx(float64(i)) }

// atx is the line's value at a fractional bar index.
func (l line) atx(x float64) float64 {
	return l.a.price + (l.b.price-l.a.price)*(x-float64(l.a.i))/float64(l.b.i-l.a.i)
}

// unixAt is the time at a fractional bar index, between the two bars around it.
func unixAt(bars []bar, x float64) int64 {
	i := int(x)
	if i == len(bars)-1 {
		return bars[i].unix()
	}
	return bars[i].unix() + int64(math.Round((x-float64(i))*float64(bars[i+1].unix()-bars[i].unix())))
}

// flat is a horizontal line at price.
func flat(price float64) line { return line{swing{0, price, false}, swing{1, price, false}} }

func atr(bars []bar) []float64 {
	out := make([]float64, len(bars))
	sum := 0.0
	for i, b := range bars {
		tr := b.high - b.low
		if i > 0 {
			tr = math.Max(tr, math.Max(math.Abs(b.high-bars[i-1].close), math.Abs(b.low-bars[i-1].close)))
		}
		if i < atrPeriod {
			sum += tr
			out[i] = sum / float64(i+1)
		} else {
			out[i] = (out[i-1]*(atrPeriod-1) + tr) / atrPeriod
		}
	}
	return out
}

// highFirst orders one bar's extremes by its body: a down bar made its high first, an up bar its low.
func highFirst(b bar) bool { return b.close < b.open }

// extreme is the bar with the highest high (or lowest low) in bars[from:to+1], the first one on a tie.
func extreme(bars []bar, from, to int, high bool) int {
	best := from
	for i := from + 1; i <= to; i++ {
		if high && bars[i].high > bars[best].high || !high && bars[i].low < bars[best].low {
			best = i
		}
	}
	return best
}

func swings(bars []bar, a []float64) []swing {
	sw, _ := confirmedSwings(bars, a)
	return sw
}

// confirmedSwings is swings with, for each swing, the bar that confirmed it: the bar whose reversal reached
// swingReversal×ATR, which may be the swing's own bar.
func confirmedSwings(bars []bar, a []float64) ([]swing, []int) {
	var out []swing
	var at []int
	hi, lo, dir := 0, 0, 0
	for i := 1; i < len(bars); i++ {
		b, limit := bars[i], swingReversal*a[i]
		if limit <= 0 {
			// Bars with no range have no ATR, and a zero reversal would confirm a swing on every bar.
			continue
		}
		if dir == 0 {
			if b.high > bars[hi].high {
				hi = i
			}
			if b.low < bars[lo].low {
				lo = i
			}
			if bars[hi].high-bars[lo].low >= limit {
				if hi < lo || hi == lo && highFirst(bars[hi]) {
					out, dir = append(out, swing{hi, bars[hi].high, true}), -1
				} else {
					out, dir = append(out, swing{lo, bars[lo].low, false}), 1
				}
				at = append(at, i)
			}
			continue
		}
		// The bar's two extremes come in body order, and each can end the leg in progress: one bar can make a new
		// extreme and then confirm it, or confirm the old extreme and then its own opposite one.
		for _, high := range [2]bool{highFirst(b), !highFirst(b)} {
			switch {
			case dir == 1 && high:
				if b.high > bars[hi].high {
					hi = i
				}
			case dir == 1:
				if bars[hi].high-b.low >= limit {
					// The new leg's low so far is the lowest low since the high, which may predate this bar when ATR
					// fell; a swing bar that made its high first also made its low inside the new leg.
					from := hi + 1
					if highFirst(bars[hi]) {
						from = hi
					}
					out, dir, lo = append(out, swing{hi, bars[hi].high, true}), -1, extreme(bars, from, i, false)
					at = append(at, i)
				}
			case !high:
				if b.low < bars[lo].low {
					lo = i
				}
			default:
				if b.high-bars[lo].low >= limit {
					from := lo + 1
					if !highFirst(bars[lo]) {
						from = lo
					}
					out, dir, hi = append(out, swing{lo, bars[lo].low, false}), 1, extreme(bars, from, i, true)
					at = append(at, i)
				}
			}
		}
	}
	return out, at
}

// Family order breaks ties on the same last anchor: the more specific pattern names the swings.
const (
	rankPush = iota
	rankTriangle
	rankDouble
	rankChannel
)

// wedge: pushes p1, p2, p3 with the swings m1 between p1 and p2 and m2 between p2 and p3 form a wedge when each push is
// beyond the last by pushStep×ATR and no larger than wedgeStep times the push before, the swings between move the same
// way, and the leg into the third push is shorter than the leg into the second by wedgeNarrow×ATR: a parallel channel,
// a megaphone or an accelerating run is not one.
func wedge(a []float64, high bool, p1, m1, p2, m2, p3 swing) bool {
	d := sign(high)
	s1, s2, tol := d*(p2.price-p1.price), d*(p3.price-p2.price), a[p3.i]
	return tol > 0 && s1 > pushStep*a[p2.i] && s2 > pushStep*tol && s2 <= wedgeStep*s1 && d*(m2.price-m1.price) > 0 &&
		d*(p2.price-m1.price)-d*(p3.price-m2.price) > wedgeNarrow*tol
}

// coil: a triangle's swings close in. On a sloped side no swing stands further out than the one before by more than
// stepTol×ATR, and the middle swing of a three-swing side touches its line, at most touchTol×ATR inside it (the
// containment test bounds it outside). hs and ls are the window's highs and lows, up and lo its lines.
func coil(hs, ls []swing, up, lo line, flatUp, flatLo bool, tol float64) bool {
	ok := true
	for k := 1; k < len(hs); k++ {
		ok = ok && (flatUp || hs[k].price <= hs[k-1].price+stepTol*tol)
	}
	for k := 1; k < len(ls); k++ {
		ok = ok && (flatLo || ls[k].price >= ls[k-1].price-stepTol*tol)
	}
	if len(hs) == 3 {
		ok = ok && up.at(hs[1].i)-hs[1].price <= touchTol*tol
	}
	if len(ls) == 3 {
		ok = ok && ls[1].price-lo.at(ls[1].i) <= touchTol*tol
	}
	return ok
}

func detect(bars []bar) ([]Structure, []Plan) {
	plans := []Plan{}
	if len(bars) < atrPeriod+2 {
		return []Structure{}, plans
	}
	a := atr(bars)
	sw, confirmed := confirmedSwings(bars, a)
	last := len(bars) - 1
	var found []Structure
	point := func(w swing) Point { return Point{bars[w.i].unix(), w.price} }
	segment := func(l line) Line { return Line{point(l.a), point(l.b)} }
	// add records a structure, alive or ended (see ending); an ended one has no setups. An ended two-line kind's boundary
	// lines run to where it ended; three pushes keep theirs at the last push.
	add := func(kind string, rank int, anchors []swing, lines []line, upper, lower line, buy, sell *setup) {
		end := anchors[len(anchors)-1].i
		if a[end] <= 0 {
			return
		}
		x, ended := ending(bars, a, end, upper, lower)
		s := Structure{Kind: kind, Ended: ended, end: int(math.Ceil(x)), rank: rank, swings: anchors}
		if !ended {
			s.long, s.short = buy, sell
		}
		for _, w := range anchors {
			side := "low"
			if w.high {
				side = "high"
			}
			s.Anchors = append(s.Anchors, Anchor{bars[w.i].unix(), w.price, side})
		}
		for _, l := range lines {
			drawn := segment(l)
			if ended && rank != rankPush {
				drawn.To = Point{unixAt(bars, x), l.atx(x)}
			}
			s.Lines = append(s.Lines, drawn)
		}
		found = append(found, s)
	}
	// Pushes: for each run of higher highs (or lower lows), the longest window of pushes ending at its last push in which
	// every push is beyond the one before by pushStep×ATR and no larger than wedgeStep times the push before it, each push
	// starts from a swing beyond the one the next push starts from (lower highs before pushes down), and the last three
	// form a wedge. Three to maxPushes pushes are offered; a longer window is a channel and gives nothing, and so does a
	// run whose last three fail, with no earlier window tried. The zigzag's first swing has no swing before it and cannot
	// open a window: the extreme of the bars before it would never pass the test, since the bar that confirmed the first
	// swing came after it and lies beyond that extreme, and the swing after the first push is at or beyond that bar.
	for _, high := range []bool{true, false} {
		d := sign(high)
		var side []int
		for k, w := range sw {
			if w.high == high {
				side = append(side, k)
			}
		}
		beyond := func(x, y swing) bool { return d*(x.price-y.price) > pushStep*a[x.i] }
		push := func(j int) swing { return sw[side[j]] }
		from := func(j int) swing { return sw[side[j]-1] } // the swing push j starts from
		step := func(j int) float64 { return d * (push(j).price - push(j-1).price) }
		run := 1
		for j := 1; j < len(side); j++ {
			if !beyond(push(j), push(j-1)) {
				run = 1
				continue
			}
			run++
			if run < 3 || j < len(side)-1 && beyond(push(j+1), push(j)) {
				continue
			}
			f := j - 2
			if side[f] == 0 || !wedge(a, high, push(j-2), from(j-1), push(j-1), from(j), push(j)) ||
				d*(from(f+1).price-from(f).price) <= 0 {
				continue
			}
			for f > j-run+1 && side[f-1] > 0 && d*(from(f).price-from(f-1).price) > 0 && step(f+1) <= wedgeStep*step(f) {
				f--
			}
			if j-f+1 > maxPushes {
				continue
			}
			var pts []swing
			var lines []line
			var legs []Line
			// The tint runs along the pushes and back along the swings between them.
			var fill, back []Point
			for k := f; k <= j; k++ {
				pts, legs, fill = append(pts, push(k)), append(legs, segment(line{from(k), push(k)})), append(fill, point(push(k)))
				if k > f {
					lines, back = append(lines, line{push(k - 1), push(k)}), append([]Point{point(from(k))}, back...)
				}
			}
			fill = append(fill, back...)
			// Enter beyond the last push's bar, stop at its extreme, exit at the swing before it.
			q, target := push(j), from(j).price
			to := func(float64) float64 { return target }
			n := len(found)
			if high {
				signal := flat(bars[q.i].low)
				add("three_push_up", rankPush, pts, lines, flat(q.price), signal, nil, &setup{entry: signal, stop: q.price, target: to})
			} else {
				signal := flat(bars[q.i].high)
				add("three_push_down", rankPush, pts, lines, signal, flat(q.price), &setup{entry: signal, stop: q.price, target: to}, nil)
			}
			if len(found) > n {
				found[n].Fill, found[n].Legs = fill, legs
			}
		}
	}
	// Double top and bottom: two equal extremes up to doubleReach swings of their side apart with no swing between them
	// beyond either, and the neckline at the extreme opposite swing between them. Each last extreme takes the nearest
	// such partner.
	for k := 2; k < len(sw); k++ {
		y := sw[k]
		d := sign(y.high)
		neck, far := sw[k-1], math.Inf(-1) // far: d × the furthest-out swing on their side between them
		for j := k - 2; j >= 0 && j >= k-2*doubleReach && far <= d*y.price; j -= 2 {
			x := sw[j]
			if d*(neck.price-sw[j+1].price) > 0 {
				neck = sw[j+1]
			}
			if far > d*x.price || math.Abs(x.price-y.price) > equalTol*a[y.i] {
				far = math.Max(far, d*x.price)
				continue
			}
			lines := []line{{x, y}, {swing{x.i, neck.price, !neck.high}, swing{y.i, neck.price, !neck.high}}}
			if x.high {
				top := math.Max(x.price, y.price)
				add("double_top", rankDouble, []swing{x, neck, y}, lines, flat(top), flat(neck.price), nil,
					&setup{entry: flat(neck.price), stop: top, target: measured(neck.price, top, false)})
			} else {
				bottom := math.Min(x.price, y.price)
				add("double_bottom", rankDouble, []swing{x, neck, y}, lines, flat(neck.price), flat(bottom),
					&setup{entry: flat(neck.price), stop: bottom, target: measured(bottom, neck.price, true)}, nil)
			}
			break
		}
	}
	// Triangles and channels: for each last swing, the widest window of 5 or 6 swings (three touches on one line, two
	// or three on the other, so a four-swing W or M stays a double) whose boundary lines run through its first and last
	// highs and lows and hold its inner swings.
	for e := len(sw) - 1; e >= 4; e-- {
		tri, ch := false, false
		for n := 6; n >= 5; n-- {
			if e-n+1 < 0 {
				continue
			}
			w := sw[e-n+1 : e+1]
			tol := a[w[n-1].i]
			var hs, ls []swing
			for _, p := range w {
				if p.high {
					hs = append(hs, p)
				} else {
					ls = append(ls, p)
				}
			}
			up, lo := line{hs[0], hs[len(hs)-1]}, line{ls[0], ls[len(ls)-1]}
			held := true
			for _, p := range hs {
				held = held && p.price <= up.at(p.i)+containTol*tol
			}
			for _, p := range ls {
				held = held && p.price >= lo.at(p.i)-containTol*tol
			}
			if !held {
				continue
			}
			i0, i1 := w[0].i, w[n-1].i
			riseUp, riseLo := up.at(i1)-up.at(i0), lo.at(i1)-lo.at(i0)
			start, end := up.at(i0)-lo.at(i0), up.at(i1)-lo.at(i1)
			flatUp, flatLo := math.Abs(riseUp) <= flatTol*tol, math.Abs(riseLo) <= flatTol*tol
			lines := []line{{up.a, up.b}, {lo.a, lo.b}}
			if !tri && coil(hs, ls, up, lo, flatUp, flatLo, tol) && end > 0 && start-end >= convergeMin*tol {
				kind := ""
				switch {
				case flatUp && riseLo > flatTol*tol:
					kind = "ascending_triangle"
				case flatLo && riseUp < -flatTol*tol:
					kind = "descending_triangle"
				case riseUp < -flatTol*tol && riseLo > flatTol*tol:
					kind = "symmetric_triangle"
				}
				if kind != "" {
					tri = true
					// Buy above the upper line, stop at the newest low inside, target the height from the highest high to
					// the lowest low up as a share of that high (measured); the short mirrors it below the lower line.
					top, bottom := hs[0].price, ls[0].price
					for _, p := range hs {
						top = math.Max(top, p.price)
					}
					for _, p := range ls {
						bottom = math.Min(bottom, p.price)
					}
					var buy, sell *setup
					if kind != "descending_triangle" {
						buy = &setup{entry: up, stop: ls[len(ls)-1].price, target: measured(bottom, top, true)}
					}
					if kind != "ascending_triangle" {
						sell = &setup{entry: lo, stop: hs[len(hs)-1].price, target: measured(bottom, top, false)}
					}
					add(kind, rankTriangle, w, lines, up, lo, buy, sell)
				}
			}
			if !ch && !flatUp && !flatLo && riseUp*riseLo > 0 && math.Abs(start-end) <= parallelTol*tol {
				ch = true
				// A limit entry back at the line on the trend side, the stop at the channel's newest swing on that side,
				// the target at the other line.
				var newest swing
				for _, p := range w {
					if p.high == (riseUp < 0) {
						newest = p
					}
				}
				upper, lower := up.at(last), lo.at(last)
				// A flag: the nearest swing before the window on the channel's far side (a high for a rising channel)
				// stands beyond the channel's extreme on that side (its highest high) by more than the channel's height, so
				// the channel is a pause after a spike against it. The extreme, not the far line read back at that swing:
				// a steep channel's line runs back under any earlier high. Then the breakout through the near line is
				// offered instead, a stop entry beyond it as a triangle's, stopped at the newest swing inside on the far
				// side and aimed one channel height past the entry, measured between the lines at the last swing.
				d := sign(riseUp > 0)
				far, flag := math.Inf(-1), false
				for _, p := range w {
					if p.high == (riseUp > 0) {
						far = math.Max(far, d*p.price)
					}
				}
				for k := e - n; k >= 0 && k >= e-n-1; k-- {
					if p := sw[k]; p.high == (riseUp > 0) {
						flag = d*p.price-far > end
						break
					}
				}
				switch {
				case riseUp > 0 && flag:
					add("ascending_channel", rankChannel, w, lines, up, lo, nil, &setup{entry: lo, stop: hs[len(hs)-1].price, target: measured(lo.at(i1), up.at(i1), false)})
				case riseUp > 0:
					add("ascending_channel", rankChannel, w, lines, up, lo, &setup{entry: lo, limit: true, open: confirmed[e], stop: newest.price, target: func(float64) float64 { return upper }}, nil)
				case flag:
					add("descending_channel", rankChannel, w, lines, up, lo, &setup{entry: up, stop: ls[len(ls)-1].price, target: measured(lo.at(i1), up.at(i1), true)}, nil)
				default:
					add("descending_channel", rankChannel, w, lines, up, lo, nil, &setup{entry: up, limit: true, open: confirmed[e], stop: newest.price, target: func(float64) float64 { return lower }})
				}
			}
		}
	}
	sort.SliceStable(found, func(x, y int) bool {
		lx, ly := found[x].swings[len(found[x].swings)-1].i, found[y].swings[len(found[y].swings)-1].i
		if lx != ly {
			return lx > ly
		}
		return found[x].rank < found[y].rank
	})
	// A structure that reuses two swings of a newer (or more specific) one is the same move named twice. Alive structures
	// come first; while fewer than minStructures are alive, the newest ones that ended within maxEndedAge bars fill the
	// list up to minStructures.
	var alive, recent []Structure
	for _, s := range found {
		if !s.Ended {
			alive = append(alive, s)
		} else if last-s.end <= maxEndedAge {
			recent = append(recent, s)
		}
	}
	kept := []Structure{}
	for _, s := range append(alive, recent...) {
		if len(kept) == maxStructures || s.Ended && len(kept) >= minStructures {
			break
		}
		repeated := false
		for _, k := range kept {
			shared := 0
			for _, p := range s.swings {
				for _, q := range k.swings {
					if p == q {
						shared++
					}
				}
			}
			repeated = repeated || shared >= 2
		}
		if !repeated {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 || kept[0].Ended {
		return kept, plans
	}
	from := kept[0].swings[len(kept[0].swings)-1].i
	if p := kept[0].long.plan(bars, a, from, true); p != nil {
		plans = append(plans, *p)
	}
	if p := kept[0].short.plan(bars, a, from, false); p != nil {
		plans = append(plans, *p)
	}
	return kept, plans
}
