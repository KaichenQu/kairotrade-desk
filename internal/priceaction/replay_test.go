package priceaction

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// The structure replay: not part of the server, and skipped unless KAIRO_REPLAY names the run. It reads the history
// scripts/pa-replay-fetch.sh caches under .cache/pa-replay and replays the detector cut by cut:
//
//	KAIRO_REPLAY=<label> sh scripts/go.sh test ./internal/priceaction -run TestReplay -v -timeout 60m
//
// KAIRO_REPLAY_INTERVAL=1h replays the hourly set. KAIRO_REPLAY_FINAL=1 adds the last 30% of dates: run it once, at
// the end, and never tune on it. KAIRO_REPLAY_PROVISIONAL=1 adds the provisional third push. Every run appends one line
// per split and view to .cache/pa-replay/runlog.txt.
//
// Two views are scored. First appearance: one order per plan identity, filled on its first touch and never scored
// again. Desk: one order per distinct entry the desk shows (identity plus how far a wick moved the entry beyond its
// line, which the entry then follows), and a plan shown again after a withdrawal or an expiry is a new order from that cut.
const (
	replayWindow    = 200  // the route reads the last 200 closed bars
	replayCost      = 0.05 // × ATR, charged on entry and again on exit
	replayUnfilled  = 20   // bars an order may rest unfilled
	replayHold      = 60   // bars a filled trade may run before it closes at that bar's close
	replayPurge     = 60   // bars dropped before each later split
	replayDraws     = 20   // random entries per filled trade
	replayBoot      = 2000 // bootstrap rounds
	replayMinFilled = 30
)

type replaySeries struct {
	sym   string
	bars  []bar
	dates []string // New York date of each bar
	weeks []string // ISO week of each bar
}

func loadReplay(t *testing.T, dir string) []replaySeries {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) == 0 {
		t.Fatalf("no history in %s: run scripts/pa-replay-fetch.sh", dir)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	var out []replaySeries
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Chart struct {
				Result []struct {
					Timestamp  []int64
					Indicators struct {
						Quote []struct{ Open, High, Low, Close []*float64 }
					}
				}
			}
		}
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Chart.Result) == 0 || len(doc.Chart.Result[0].Indicators.Quote) == 0 {
			t.Fatalf("%s: unreadable chart", f)
		}
		r := doc.Chart.Result[0]
		q := r.Indicators.Quote[0]
		s := replaySeries{sym: strings.TrimSuffix(filepath.Base(f), ".json")}
		for i, ts := range r.Timestamp {
			if i >= len(q.Close) || q.Open[i] == nil || q.High[i] == nil || q.Low[i] == nil || q.Close[i] == nil {
				continue
			}
			o, h, l, c := *q.Open[i], *q.High[i], *q.Low[i], *q.Close[i]
			if l <= 0 || h < math.Max(o, c) || l > math.Min(o, c) || len(s.bars) > 0 && float64(ts*1000) <= s.bars[len(s.bars)-1].stamp {
				continue
			}
			at := time.Unix(ts, 0).In(ny)
			y, w := at.ISOWeek()
			s.bars = append(s.bars, bar{"", float64(ts * 1000), o, h, l, c})
			s.dates = append(s.dates, at.Format("2006-01-02"))
			s.weeks = append(s.weeks, fmt.Sprintf("%d-%02d", y, w))
		}
		if len(s.bars) > replayWindow+replayHold {
			out = append(out, s)
		}
	}
	return out
}

// offer is one plan the detector returns at a cut. Its key is the plan's identity: kind, side and confirmed anchors, so
// a plan whose levels move is still one plan. Entry type, the moved entry and the entry line come from the detector.
type offer struct {
	key, kind, side           string
	limit, provisional, moved bool
	entry, stop, target       float64
	line                      func(i int) float64 // the entry line's value at global bar i
	anchor                    int                 // global index of the plan's last confirmed anchor
}

// offersAt adapts the detector's output at one cut; base is the global index of win[0].
func offersAt(win []bar, base int) ([]offer, []Structure) {
	structures, plans := detect(win)
	var out []offer
	add := func(key, kind string, p Plan, provisional bool, anchor int) {
		out = append(out, offer{key: key, kind: kind, side: p.Side, limit: p.Limit, provisional: provisional, moved: p.moved,
			entry: p.Entry, stop: p.Stop, target: p.Target, line: func(i int) float64 { return p.line.at(i - base) }, anchor: anchor})
	}
	for _, p := range plans {
		s := structures[0]
		add(structureKey(s)+"|"+p.Side, s.Kind, p, false, base+s.swings[len(s.swings)-1].i)
	}
	// A provisional plan is untraded by construction, so its anchor is the cut itself.
	if os.Getenv("KAIRO_REPLAY_PROVISIONAL") == "1" {
		if p := thirdPush(win); p != nil {
			add(fmt.Sprintf("%s|%d|%d|provisional", p.kind, p.anchors[0].Time, p.anchors[1].Time), p.kind, p.plan, true, base+len(win)-1)
		}
	}
	return out, structures
}

func structureKey(s Structure) string {
	k := s.Kind
	for _, a := range s.Anchors {
		k += fmt.Sprintf("|%d%s", a.Time, a.Side[:1])
	}
	return k
}

type replayTrade struct {
	r, matched, rr, excess float64
	week                   string
	outcome                byte // w, l or t (closed at the holding limit)
	tie                    bool
}

type replayPlan struct {
	row, split           string
	past, through, moved bool   // past: the cut's close is already past the entry; through: a bar since the anchor went beyond its line
	gap                  bool   // a limit entry filled on a gap past its stop
	end                  string // filled, withdrawn, expired, skipped, open
	trade                *replayTrade
}

// book holds one view's plans across all symbols.
type book struct {
	desk  bool
	plans []replayPlan
}

type replayGeo struct {
	kind, split   string
	dist          float64 // mean ATR distance of the swings inside the span to the nearest line
	inside, ahead int     // of the next 5 closes, how many sit between the lines
}

type replayRun struct {
	first, desk *book
	geo         []replayGeo
	cuts        map[string]int            // cuts per split
	covered     map[string]map[string]int // split -> row -> cuts where the detector returns a plan of that row
	split       func(date string) string
	bounds      map[string][2]string
}

func rowOf(kind, side string, provisional bool) string {
	if provisional {
		return kind + " (provisional)|" + side
	}
	return kind + "|" + side
}

// fill resolves one bar against a resting order: the fill price, whether it filled, whether the bar skipped it (a stop
// entry opening at or past its target), and whether it filled on a gap past its stop (a limit entry opening beyond the
// stop, filled and stopped at that open).
func fill(o offer, b bar) (float64, bool, bool, bool) {
	d := sign(o.side == "long")
	up := d // the way price crosses the entry
	if o.limit {
		up = -d
	}
	switch {
	case !o.limit && d*(b.open-o.target) >= 0:
		return 0, false, true, false
	case o.limit && d*(b.open-o.stop) <= 0:
		return b.open, true, false, true
	case up*(b.open-o.entry) >= 0:
		return b.open, true, false, false
	}
	wick := b.high
	if up < 0 {
		wick = b.low
	}
	return o.entry, up*(wick-o.entry) >= 0, false, false
}

// settle runs a filled trade from its fill bar: stop or target, whichever a bar reaches first, the stop when one bar
// reaches both, a gap through either at that bar's open, and the close of bar t+replayHold otherwise. On the fill
// bar only a stop entry can reach its target, since a limit entry's bar may have made its high before the fill.
func settle(bars []bar, t int, stop, target float64, long, stopEntry bool) (float64, int, byte, bool) {
	b := bars[t]
	hitStop, hitTarget := b.low <= stop, b.high >= target
	if !long {
		hitStop, hitTarget = b.high >= stop, b.low <= target
	}
	if hitStop {
		return stop, t, 'l', hitTarget && stopEntry
	}
	if hitTarget && stopEntry {
		return target, t, 'w', false
	}
	for k := t + 1; k <= t+replayHold && k < len(bars); k++ {
		b = bars[k]
		gapStop, gapTarget := b.open <= stop, b.open >= target
		hitStop, hitTarget = b.low <= stop, b.high >= target
		if !long {
			gapStop, gapTarget = b.open >= stop, b.open <= target
			hitStop, hitTarget = b.high >= stop, b.low <= target
		}
		switch {
		case gapStop:
			return b.open, k, 'l', false
		case gapTarget:
			return b.open, k, 'w', false
		case hitStop:
			return stop, k, 'l', hitTarget
		case hitTarget:
			return target, k, 'w', false
		}
	}
	end := min(t+replayHold, len(bars)-1)
	return bars[end].close, end, 't', false
}

func netR(fillPrice, exit, stop, atr float64, long bool) float64 {
	gross := exit - fillPrice
	if !long {
		gross = -gross
	}
	return (gross - 2*replayCost*atr) / math.Abs(fillPrice-stop)
}

// tradedThrough: the cut's close is already past the entry, and whether a bar after the plan's last anchor, up to the
// cut, went beyond the entry line's own value at that bar.
func tradedThrough(o offer, bars []bar, t int) (bool, bool) {
	up := sign(o.side == "long" != o.limit)
	past := up*(bars[t].close-o.entry) >= 0
	for i := o.anchor + 1; i <= t; i++ {
		wick := bars[i].high
		if up < 0 {
			wick = bars[i].low
		}
		if up*(wick-o.line(i)) > 0 {
			return past, true
		}
	}
	return past, false
}

func replaySplits(series []replaySeries) (func(string) string, map[string][2]string) {
	seen := map[string]bool{}
	for _, s := range series {
		for _, d := range s.dates[replayWindow-1:] {
			seen[d] = true
		}
	}
	dates := make([]string, 0, len(seen))
	for d := range seen {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	n := len(dates)
	test, tuneEnd := dates[n*7/10], dates[n*7/10-replayPurge]
	tune := dates[:n*7/10-replayPurge]
	m := len(tune)
	sub, fitEnd := tune[m*7/10], tune[m*7/10-replayPurge]
	bounds := map[string][2]string{"tune": {dates[0], tune[m-1]}, "sub": {sub, tune[m-1]}, "test": {test, dates[n-1]}}
	return func(d string) string {
		switch {
		case d >= test:
			return "test"
		case d >= tuneEnd:
			return "purge"
		case d >= sub:
			return "sub"
		case d >= fitEnd:
			return "subpurge"
		}
		return "fit"
	}, bounds
}

func replaySeriesRun(run *replayRun, s replaySeries, spy map[float64]int, spyBars []bar) {
	bars := s.bars
	ga := atr(bars)
	h := fnv.New64a()
	h.Write([]byte(s.sym))
	rng := rand.New(rand.NewSource(int64(h.Sum64())))
	cutsBySplit := map[string][]int{}
	for t := replayWindow - 1; t+1 < len(bars); t++ {
		sp := run.split(s.dates[t])
		cutsBySplit[sp] = append(cutsBySplit[sp], t)
	}
	matched := func(sp string, riskATR, rewardATR float64, long bool) float64 {
		cuts := cutsBySplit[sp]
		sum := 0.0
		for k := 0; k < replayDraws; k++ {
			r := cuts[rng.Intn(len(cuts))]
			a, open := ga[r], bars[r+1].open
			stop, target := open-riskATR*a, open+rewardATR*a
			if !long {
				stop, target = open+riskATR*a, open-rewardATR*a
			}
			exit, _, _, _ := settle(bars, r+1, stop, target, long, true)
			sum += netR(open, exit, stop, a, long)
		}
		return sum / replayDraws
	}
	type order struct {
		offer
		plan, first int // plan indexes the book's plans
		atr         float64
	}
	type state struct {
		b       *book
		pending map[string]*order
		done    map[string]bool
	}
	states := []*state{{run.first, map[string]*order{}, map[string]bool{}}, {run.desk, map[string]*order{}, map[string]bool{}}}
	trade := func(o *order, sp string, t int, price float64, gap bool) *replayTrade {
		long := o.side == "long"
		exit, end, outcome, tie := price, t, byte('l'), false
		risk := math.Abs(price - o.stop)
		r := 0.0
		if gap {
			// Filled and stopped at the same open: the costs, in units of the planned risk.
			risk = math.Abs(o.entry - o.stop)
			r = -2 * replayCost * o.atr / risk
		} else {
			exit, end, outcome, tie = settle(bars, t, o.stop, o.target, long, !o.limit)
			r = netR(price, exit, o.stop, o.atr, long)
		}
		reward := math.Abs(o.target - price)
		tr := &replayTrade{r: r, rr: risk / (risk + reward), week: s.weeks[t], outcome: outcome, tie: tie, excess: math.NaN()}
		tr.matched = matched(sp, risk/o.atr, reward/o.atr, long)
		gross := sign(long) * (exit - price)
		if a, ok := spy[bars[t].stamp]; ok {
			if b, ok := spy[bars[end].stamp]; ok {
				tr.excess = 100 * ((gross-2*replayCost*o.atr)/price - (spyBars[b].close/spyBars[a].open - 1))
			}
		}
		return tr
	}
	geoSeen := map[string]bool{}
	index := map[int64]int{}
	for i, b := range bars {
		index[b.unix()] = i
	}
	for t := replayWindow - 1; t < len(bars); t++ {
		sp := run.split(s.dates[t])
		// Bar t against the orders resting since cut t-1, before the detector sees it.
		for _, st := range states {
			for k, o := range st.pending {
				p := &st.b.plans[o.plan]
				price, filled, skipped, gap := fill(o.offer, bars[t])
				switch {
				case skipped:
					p.end = "skipped"
				case filled:
					p.end, p.gap, p.trade = "filled", gap, trade(o, p.split, t, price, gap)
				case t-o.first >= replayUnfilled:
					p.end = "expired"
				default:
					continue
				}
				delete(st.pending, k)
				st.done[k] = !st.b.desk || p.end != "expired"
			}
		}
		if t+1 >= len(bars) {
			break
		}
		base := t - replayWindow + 1
		offers, structures := offersAt(bars[base:t+1], base)
		run.cuts[sp]++
		if run.covered[sp] == nil {
			run.covered[sp] = map[string]int{}
		}
		rows := map[string]bool{}
		for _, f := range offers {
			rows[rowOf(f.kind, f.side, f.provisional)] = true
			rows["all|"] = true
		}
		for r := range rows {
			run.covered[sp][r]++
		}
		for _, st := range states {
			seen := map[string]bool{}
			for _, f := range offers {
				k := f.key
				if st.b.desk {
					// A moved entry follows its line at the poke's excess, so the excess, not the price, names it.
					level := "line"
					if f.moved {
						level = fmt.Sprintf("line%+.6g", f.entry-f.line(t))
					}
					k += "|" + level
				}
				if st.done[k] || seen[k] {
					continue
				}
				seen[k] = true
				if o, ok := st.pending[k]; ok {
					if f.provisional && (f.entry != o.entry || f.stop != o.stop) {
						st.b.plans[o.plan].moved = true
					}
					o.offer, o.atr = f, ga[t]
					continue
				}
				p := replayPlan{row: rowOf(f.kind, f.side, f.provisional), split: sp, end: "open"}
				p.past, p.through = tradedThrough(f, bars, t)
				st.b.plans = append(st.b.plans, p)
				st.pending[k] = &order{offer: f, plan: len(st.b.plans) - 1, first: t, atr: ga[t]}
			}
			for k, o := range st.pending {
				if !seen[k] {
					st.b.plans[o.plan].end = "withdrawn"
					delete(st.pending, k)
					st.done[k] = !st.b.desk
				}
			}
		}
		// Geometry of each newly drawn boundary structure, independent of any plan.
		var sw []swing
		for _, st := range structures {
			key := structureKey(st)
			if st.Ended || geoSeen[key] || strings.HasPrefix(st.Kind, "three_push") || len(st.Lines) != 2 {
				continue
			}
			geoSeen[key] = true
			if sw == nil {
				win := bars[base : t+1]
				sw = swings(win, atr(win))
			}
			value := func(l Line, i int) float64 {
				a, b := index[l.From.Time], index[l.To.Time]
				if a == b {
					return l.From.Price
				}
				return l.From.Price + (l.To.Price-l.From.Price)*float64(i-a)/float64(b-a)
			}
			first, last := index[st.Anchors[0].Time], index[st.Anchors[len(st.Anchors)-1].Time]
			g := replayGeo{kind: st.Kind, split: sp}
			n := 0
			for _, w := range sw {
				i := base + w.i
				if i < first || i > last {
					continue
				}
				g.dist += math.Min(math.Abs(w.price-value(st.Lines[0], i)), math.Abs(w.price-value(st.Lines[1], i))) / ga[i]
				n++
			}
			if n > 0 {
				g.dist /= float64(n)
			}
			for k := t + 1; k <= t+5 && k < len(bars); k++ {
				x, y := value(st.Lines[0], k), value(st.Lines[1], k)
				c := bars[k].close
				g.ahead++
				if c >= math.Min(x, y) && c <= math.Max(x, y) {
					g.inside++
				}
			}
			run.geo = append(run.geo, g)
		}
	}
}

// boot is a block bootstrap of the mean over entry weeks: trades opened in one week, on any symbol, resample together.
func boot(trades []*replayTrade, value func(*replayTrade) float64, seed int64) (float64, float64, float64) {
	type block struct{ sum, n float64 }
	byWeek := map[string]*block{}
	var weeks []string
	total, count := 0.0, 0.0
	for _, tr := range trades {
		b := byWeek[tr.week]
		if b == nil {
			b = &block{}
			byWeek[tr.week] = b
			weeks = append(weeks, tr.week)
		}
		v := value(tr)
		b.sum += v
		b.n++
		total += v
		count++
	}
	if count == 0 {
		return math.NaN(), math.NaN(), math.NaN()
	}
	sort.Strings(weeks)
	rng := rand.New(rand.NewSource(seed))
	means := make([]float64, replayBoot)
	for k := range means {
		s, n := 0.0, 0.0
		for range weeks {
			b := byWeek[weeks[rng.Intn(len(weeks))]]
			s += b.sum
			n += b.n
		}
		means[k] = s / n
	}
	sort.Float64s(means)
	return total / count, means[replayBoot*25/1000], means[replayBoot*975/1000]
}

func pct(a, b int) string {
	if b == 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(a)/float64(b))
}

func (run *replayRun) report(b *book, name string, splits ...string) (string, string) {
	in := map[string]bool{}
	for _, s := range splits {
		in[s] = true
	}
	type agg struct {
		plans, past, through, filled, withdrawn, skipped, gaps, moved, wins, losses, timeouts, ties int
		trades                                                                                      []*replayTrade
	}
	rows := map[string]*agg{}
	for i := range b.plans {
		p := &b.plans[i]
		if !in[p.split] || p.end == "open" {
			continue
		}
		for _, r := range []string{p.row, "all|"} {
			a := rows[r]
			if a == nil {
				a = &agg{}
				rows[r] = a
			}
			a.plans++
			if p.past {
				a.past++
			}
			if p.through {
				a.through++
			}
			if p.moved {
				a.moved++
			}
			switch p.end {
			case "withdrawn":
				a.withdrawn++
			case "skipped":
				a.skipped++
			case "filled":
				a.filled++
				if p.gap {
					a.gaps++
				}
				a.trades = append(a.trades, p.trade)
				switch p.trade.outcome {
				case 'w':
					a.wins++
				case 'l':
					a.losses++
				default:
					a.timeouts++
				}
				if p.trade.tie {
					a.ties++
				}
			}
		}
	}
	cuts := 0
	covered := map[string]int{}
	for s := range in {
		cuts += run.cuts[s]
		for r, n := range run.covered[s] {
			covered[r] += n
		}
	}
	names := make([]string, 0, len(rows))
	for r := range rows {
		if r != "all|" {
			names = append(names, r)
		}
	}
	sort.Strings(names)
	names = append(names, "all|")
	view := "first appearance"
	if b.desk {
		view = "desk view"
	}
	out := &strings.Builder{}
	log := &strings.Builder{}
	fmt.Fprintf(out, "\n%s, %s (%s to %s; %d symbol-bars). Survivorship: today's liquid names, so long results are flattered.\n\n", name, view, run.bounds[name][0], run.bounds[name][1], cuts)
	fmt.Fprintln(out, "| kind | side | plans | close past entry at first | traded beyond entry line since anchor | fill | withdrawn | skipped | filled | gap past stop | W/L/T | ties | net mean R [95%] | random R | R − random [95%] | risk/(risk+reward) | excess over SPY % | moved | coverage | verdict |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for k, r := range names {
		a := rows[r]
		kind, side, _ := strings.Cut(r, "|")
		mean, lo, hi := boot(a.trades, func(t *replayTrade) float64 { return t.r }, int64(k))
		rnd, _, _ := boot(a.trades, func(t *replayTrade) float64 { return t.matched }, int64(k))
		diff, dlo, dhi := boot(a.trades, func(t *replayTrade) float64 { return t.r - t.matched }, int64(k))
		rr, ex, exn := 0.0, 0.0, 0
		for _, t := range a.trades {
			rr += t.rr
			if !math.IsNaN(t.excess) {
				ex += t.excess
				exn++
			}
		}
		verdict := "no edge"
		switch {
		case a.filled < replayMinFilled:
			verdict = "too few to tell"
		case lo > 0 && dlo > 0:
			verdict = "edge"
		}
		moved := "—"
		if strings.Contains(kind, "provisional") {
			moved = pct(a.moved, a.plans)
		}
		f := func(v float64) string {
			if math.IsNaN(v) {
				return "—"
			}
			return fmt.Sprintf("%+.2f", v)
		}
		ci := func(m, l, h float64) string {
			if math.IsNaN(m) {
				return "—"
			}
			return fmt.Sprintf("%+.2f [%+.2f, %+.2f]", m, l, h)
		}
		rrs, exs := "—", "—"
		if a.filled > 0 {
			rrs = fmt.Sprintf("%.2f", rr/float64(a.filled))
		}
		if exn > 0 {
			exs = fmt.Sprintf("%+.2f", ex/float64(exn))
		}
		fmt.Fprintf(out, "| %s | %s | %d | %s | %s | %s | %s | %d | %d | %d | %d/%d/%d | %d | %s | %s | %s | %s | %s | %s | %s | %s |\n", kind, side, a.plans, pct(a.past, a.plans), pct(a.through, a.plans), pct(a.filled, a.plans), pct(a.withdrawn, a.plans), a.skipped, a.filled, a.gaps, a.wins, a.losses, a.timeouts, a.ties, ci(mean, lo, hi), f(rnd), ci(diff, dlo, dhi), rrs, exs, moved, pct(covered[r], cuts), verdict)
		fmt.Fprintf(log, " %s/%s n=%d R=%s", kind, side, a.filled, f(mean))
	}
	return out.String(), log.String()
}

// geometry is independent of outcomes and of the view.
func (run *replayRun) geometry(splits ...string) (string, string) {
	in := map[string]bool{}
	for _, s := range splits {
		in[s] = true
	}
	type gagg struct {
		n, inside, ahead int
		dist             float64
	}
	geo := map[string]*gagg{}
	for _, g := range run.geo {
		if !in[g.split] {
			continue
		}
		keys := []string{g.kind}
		if !strings.HasPrefix(g.kind, "double") {
			keys = append(keys, "triangles and channels")
		}
		for _, k := range keys {
			if geo[k] == nil {
				geo[k] = &gagg{}
			}
			geo[k].n++
			geo[k].dist += g.dist
			geo[k].inside += g.inside
			geo[k].ahead += g.ahead
		}
	}
	kinds := make([]string, 0, len(geo))
	for k := range geo {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	out, log := &strings.Builder{}, ""
	fmt.Fprintln(out, "\n| structure | drawn | mean swing distance to nearest line (ATR) | next 5 closes inside the lines |")
	fmt.Fprintln(out, "|---|---|---|---|")
	for _, k := range kinds {
		g := geo[k]
		fmt.Fprintf(out, "| %s | %d | %.3f | %s |\n", k, g.n, g.dist/float64(g.n), pct(g.inside, g.ahead))
		if k == "triangles and channels" {
			log = fmt.Sprintf(" | geo n=%d dist=%.3f in5=%s", g.n, g.dist/float64(g.n), pct(g.inside, g.ahead))
		}
	}
	return out.String(), log
}

func TestReplay(t *testing.T) {
	label := os.Getenv("KAIRO_REPLAY")
	if label == "" {
		t.Skip("set KAIRO_REPLAY=<label> to replay cached history")
	}
	interval := os.Getenv("KAIRO_REPLAY_INTERVAL")
	if interval == "" {
		interval = "1d"
	}
	root := os.Getenv("KAIRO_REPLAY_DIR")
	if root == "" {
		root = filepath.Join("..", "..", ".cache", "pa-replay")
	}
	series := loadReplay(t, filepath.Join(root, interval))
	split, bounds := replaySplits(series)
	run := &replayRun{first: &book{}, desk: &book{desk: true}, cuts: map[string]int{}, covered: map[string]map[string]int{}, split: split, bounds: bounds}
	var spy replaySeries
	for _, s := range series {
		if s.sym == "SPY" {
			spy = s
		}
	}
	spyAt := map[float64]int{}
	for i, b := range spy.bars {
		spyAt[b.stamp] = i
	}
	for _, s := range series {
		replaySeriesRun(run, s, spyAt, spy.bars)
	}
	splits := [][]string{{"tune", "fit", "subpurge", "sub"}, {"sub", "sub"}}
	if os.Getenv("KAIRO_REPLAY_FINAL") == "1" {
		splits = append(splits, []string{"test", "test"})
	}
	logFile, err := os.OpenFile(filepath.Join(root, "runlog.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	out := fmt.Sprintf("# %s, %s, %d symbols\n", label, interval, len(series))
	for _, sp := range splits {
		geo, geoLine := run.geometry(sp[1:]...)
		for _, b := range []*book{run.first, run.desk} {
			table, line := run.report(b, sp[0], sp[1:]...)
			out += table
			view := "first"
			if b.desk {
				view = "desk"
			}
			fmt.Fprintf(logFile, "%s %s %s %s %s:%s%s\n", time.Now().UTC().Format(time.RFC3339), label, interval, sp[0], view, line, geoLine)
		}
		out += geo
	}
	path := filepath.Join(root, label+"-"+interval+".md")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log(out)
}
