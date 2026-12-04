package strategy

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"reflect"
	"testing"
)

// These vector helpers are independent of the production streaming indicators.
// The script transcription below uses only Go values; it never interprets an
// expression or calls production indicator/state-machine helpers.
func refRMA(source []float64, length int) []float64 {
	out := make([]float64, len(source))
	sum, count, last := 0.0, 0, math.NaN()
	for i, x := range source {
		if !math.IsNaN(x) {
			if count < length {
				sum += x
				count++
				if count == length {
					last = sum / float64(length)
				}
			} else {
				alpha := 1 / float64(length)
				last = float64(alpha*x) + float64((1-alpha)*last)
			}
		}
		out[i] = last
	}
	return out
}
func refSMA(source []float64, length int) []float64 {
	out := make([]float64, len(source))
	for i := range source {
		sum, count := 0.0, 0
		for j := i; j >= 0 && count < length; j-- {
			if !math.IsNaN(source[j]) {
				sum += source[j]
				count++
			}
		}
		out[i] = math.NaN()
		if count == length {
			out[i] = sum / float64(length)
		}
	}
	return out
}
func refEMA(source []float64, length int) []float64 {
	out := make([]float64, len(source))
	last := math.NaN()
	alpha := 2 / float64(length+1)
	for i, x := range source {
		if !math.IsNaN(x) {
			if math.IsNaN(last) {
				last = x
			} else {
				last = float64(alpha*x) + float64((1-alpha)*last)
			}
		}
		out[i] = last
	}
	return out
}
func refRSI(source []float64, length int) []float64 {
	up, down := make([]float64, len(source)), make([]float64, len(source))
	up[0], down[0] = math.NaN(), math.NaN()
	for i := 1; i < len(source); i++ {
		up[i] = math.Max(source[i]-source[i-1], 0)
		down[i] = math.Max(source[i-1]-source[i], 0)
	}
	u, d := refRMA(up, length), refRMA(down, length)
	out := make([]float64, len(source))
	for i := range source {
		switch {
		case math.IsNaN(u[i]) || math.IsNaN(d[i]) || u[i] == 0 && d[i] == 0:
			out[i] = math.NaN()
		case d[i] == 0:
			out[i] = 100
		default:
			out[i] = 100 - 100/(1+u[i]/d[i])
		}
	}
	return out
}
func refExtrema(source []float64, length int, highest bool) []float64 {
	out := make([]float64, len(source))
	for i := range source {
		v := source[i]
		for j := max(0, i-length+1); j < i; j++ {
			if highest {
				v = math.Max(v, source[j])
			} else {
				v = math.Min(v, source[j])
			}
		}
		out[i] = v
	}
	return out
}
func refATR(bars []Bar, length int) []float64 {
	tr := make([]float64, len(bars))
	for i, b := range bars {
		tr[i] = b.High - b.Low
		if i > 0 {
			tr[i] = math.Max(tr[i], math.Max(math.Abs(b.High-bars[i-1].Close), math.Abs(b.Low-bars[i-1].Close)))
		}
	}
	return refRMA(tr, length)
}

// Pine's float comparisons quantize operands to nine decimal places.
func refQuantize(x float64) float64 {
	if math.Abs(x) >= 1<<23 {
		return x
	}
	return math.Floor(float64(x*1_000_000_000)+0.5) / 1_000_000_000
}
func refGT(a, b float64) bool { return refQuantize(a) > refQuantize(b) }
func refLT(a, b float64) bool { return refQuantize(a) < refQuantize(b) }
func refGE(a, b float64) bool { return refQuantize(a) >= refQuantize(b) }
func refLE(a, b float64) bool { return refQuantize(a) <= refQuantize(b) }

type refSignal struct {
	longEntry, shortEntry, longExit, shortExit bool
	atr                                        float64
}

// refScript transcribes the non-presentation lines in both vendored scripts in
// source order. isconfirmed is true for every input closed bar. Position guards
// are applied in refTrades. The comparison covers signals and fills, with
// brackets active on the fill bar and stop priority when both levels are reached.
func refScript(bars []Bar, fusion, useEMA, requireTurn, useExpFilter bool) []refSignal {
	close, high, low, volume := make([]float64, len(bars)), make([]float64, len(bars)), make([]float64, len(bars)), make([]float64, len(bars))
	for i, b := range bars {
		close[i], high[i], low[i], volume[i] = b.Close, b.High, b.Low, b.Volume
	}
	maLen, rsiLen, wrLen, atrLen := 50, 14, 14, 14
	rsiOB, rsiOS, wrOB, wrOS := 65.0, 35.0, -20.0, -80.0
	atrAvgLen, volLen, oscSmooth := 20, 50, 3
	atrExpMult, volMult, longTrig, shortTrig, exitMid := 1.1, 1.0, 75.0, 25.0, 50.0
	// ma = maType == "EMA" ? ta.ema(close, maLen) : ta.sma(close, maLen)
	ma := refEMA(close, maLen)
	if !useEMA && !fusion {
		ma = refSMA(close, maLen)
	}
	rsi := refRSI(close, rsiLen)
	// wr_manual: hh, ll, rng, rng==0 ? -50 : (hh-close)/rng * -100
	hh, ll := refExtrema(high, wrLen, true), refExtrema(low, wrLen, false)
	wr := make([]float64, len(bars))
	for i := range bars {
		rng := hh[i] - ll[i]
		if refQuantize(rng) == 0 {
			wr[i] = -50
		} else {
			wr[i] = (hh[i] - close[i]) / rng * -100
		}
	}
	atr := refATR(bars, atrLen)
	atrAvg, volSma := refSMA(atr, atrAvgLen), refSMA(volume, volLen)
	signals := make([]refSignal, len(bars))
	fusionValues := make([]float64, len(bars))
	longSetup, shortSetup := false, false
	for i := range bars {
		trendLong, trendShort := refGT(close[i], ma[i]), refLT(close[i], ma[i])
		rsiPrev, wrPrev := math.NaN(), math.NaN()
		if i > 0 {
			rsiPrev, wrPrev = rsi[i-1], wr[i-1]
		}
		rsiLongTurn := refLT(rsiPrev, rsiOS) && refGT(rsi[i], rsiPrev)
		rsiShortTurn := refGT(rsiPrev, rsiOB) && refLT(rsi[i], rsiPrev)
		rsiLong, rsiShort := refLT(rsi[i], rsiOS), refGT(rsi[i], rsiOB)
		if requireTurn {
			rsiLong, rsiShort = rsiLongTurn, rsiShortTurn
		}
		wrLongTurn := refLT(wrPrev, wrOS) && refGT(wr[i], wrPrev)
		wrShortTurn := refGT(wrPrev, wrOB) && refLT(wr[i], wrPrev)
		wrLong, wrShort := refLT(wr[i], wrOS), refGT(wr[i], wrOB)
		if requireTurn {
			wrLong, wrShort = wrLongTurn, wrShortTurn
		}
		previousLongSetup, previousShortSetup := longSetup, shortSetup
		if !fusion {
			longSetup = trendLong && rsiLong && wrLong
			shortSetup = trendShort && rsiShort && wrShort
			longEntry := longSetup && !previousLongSetup
			shortEntry := shortSetup && !previousShortSetup
			longExit := trendShort || shortSetup
			shortExit := trendLong || longSetup
			signals[i] = refSignal{longEntry, shortEntry, longExit, shortExit, atr[i]}
			continue
		}
		atrExp := refGT(atrAvg[i], 0) && refGT(atr[i], atrAvg[i]*atrExpMult)
		volOk := refGT(volSma[i], 0) && refGT(volume[i], volSma[i]*volMult)
		expansionOK := atrExp && volOk
		expLong, expShort := 0.0, 0.0
		if expansionOK && trendLong {
			expLong = 1
		}
		if expansionOK && trendShort {
			expShort = 1
		}
		asNumber := func(b bool) float64 {
			if b {
				return 1
			}
			return 0
		}
		scoreLong := asNumber(trendLong) + asNumber(rsiLong) + asNumber(wrLong) + expLong
		scoreShort := asNumber(trendShort) + asNumber(rsiShort) + asNumber(wrShort) + expShort
		fusionRaw := scoreLong - scoreShort
		fusionValue := (fusionRaw + 4) * 12.5
		fusionValues[i] = fusionValue
		fusionSm := math.NaN()
		if i >= oscSmooth-1 {
			sum := 0.0
			for j := i - oscSmooth + 1; j <= i; j++ {
				sum += fusionValues[j]
			}
			fusionSm = sum / float64(oscSmooth)
		}
		entryFilter := true
		if useExpFilter {
			entryFilter = expansionOK
		}
		longSetup = trendLong && refGE(fusionSm, longTrig) && entryFilter
		shortSetup = trendShort && refLE(fusionSm, shortTrig) && entryFilter
		longEntry := longSetup && !previousLongSetup
		shortEntry := shortSetup && !previousShortSetup
		longExit := refLT(fusionSm, exitMid) || refLT(close[i], ma[i])
		shortExit := refGT(fusionSm, exitMid) || refGT(close[i], ma[i])
		signals[i] = refSignal{longEntry, shortEntry, longExit, shortExit, atr[i]}
	}
	return signals
}

// refTrades is a separate simulator for the execution contract. It shares only
// public output types with production, not helpers, state or expression nodes.
func refTrades(bars []Bar, signals []refSignal, mult float64, useRisk bool) []Trade {
	trades := []Trade{}
	position := -1
	nextDirection, pendingExit := "", false
	signalIndex := 0
	entryAtr := math.NaN()
	bracketPosition := -1
	bracketATR := math.NaN()
	reissuedFromSignal := false
	ptr := func(x float64) *float64 {
		if math.IsNaN(x) {
			return nil
		}
		return &x
	}
	// Source strategy.exit levels are based on position_avg_price, not the close.
	// The site activates the first bracket on the fill bar; subsequent reissues
	// become active on the next bar. No production state helper is used here.
	bracket := func(tr *Trade, atr float64) {
		tr.RiskATR = ptr(atr)
		if !useRisk || math.IsNaN(atr) {
			return
		}
		atrStop := float64(atr * mult)
		atrTP := float64(atrStop * 1.5)
		if tr.Direction == "long" {
			tr.Stop = ptr(*tr.FillPrice - float64(atrStop))
			tr.Target = ptr(*tr.FillPrice + float64(atrTP))
		} else {
			tr.Stop = ptr(*tr.FillPrice + float64(atrStop))
			tr.Target = ptr(*tr.FillPrice - float64(atrTP))
		}
	}
	for i, b := range bars {
		// Execute commands from the preceding close on this opening tick.
		if nextDirection != "" || pendingExit {
			if position >= 0 {
				tr := &trades[position]
				stamp := b.Time
				tr.ExitTime = &stamp
				tr.ExitPrice = ptr(b.Open)
				tr.ExitReason = "rule"
				if nextDirection != "" {
					tr.ExitReason = "reverse"
				}
				position = -1
			}
			if nextDirection != "" {
				stamp := b.Time
				tr := Trade{Direction: nextDirection, SignalTime: bars[signalIndex].Time, FillTime: &stamp, FillPrice: ptr(b.Open), EntryATR: ptr(entryAtr)}
				bracket(&tr, entryAtr)
				trades = append(trades, tr)
				position = len(trades) - 1
			}
			nextDirection, pendingExit = "", false
		}
		if position >= 0 && position == bracketPosition && !math.IsNaN(bracketATR) {
			bracket(&trades[position], bracketATR)
			if reissuedFromSignal {
				trades[position].Relocks++
			}
		}
		bracketPosition = -1
		reissuedFromSignal = false
		if position >= 0 {
			tr := &trades[position]
			if tr.Stop != nil {
				hitStop, hitTarget := b.Low <= *tr.Stop, b.High >= *tr.Target
				gapStop, gapTarget := b.Open <= *tr.Stop, b.Open >= *tr.Target
				if tr.Direction == "short" {
					hitStop, hitTarget = b.High >= *tr.Stop, b.Low <= *tr.Target
					gapStop, gapTarget = b.Open >= *tr.Stop, b.Open <= *tr.Target
				}
				if hitStop || hitTarget {
					stamp := b.Time
					tr.ExitTime = &stamp
					price := *tr.Target
					tr.ExitReason = "target"
					if hitStop {
						price = *tr.Stop
						tr.ExitReason = "stop"
						if gapStop {
							price = b.Open
						}
					} else if gapTarget {
						price = b.Open
					}
					tr.ExitPrice = ptr(price)
					tr.BothInBar = hitStop && hitTarget
					position = -1
				}
			}
		}
		// Transcribe both entry blocks in Pine source order: assignment happens even
		// when pyramiding=0 makes the same-direction strategy.entry order a no-op.
		signal := signals[i]
		if signal.longEntry {
			entryAtr = signal.atr
			if position < 0 || trades[position].Direction != "long" {
				nextDirection = "long"
				signalIndex = i
			}
		}
		if signal.shortEntry {
			entryAtr = signal.atr
			if position < 0 || trades[position].Direction != "short" {
				nextDirection = "short"
				signalIndex = i
			}
		}
		// longExit/shortExit use the existing position_size, then strategy.close.
		if position >= 0 && trades[position].Direction == "long" && signal.longExit {
			pendingExit = true
		}
		if position >= 0 && trades[position].Direction == "short" && signal.shortExit {
			pendingExit = true
		}
		// Re-issued exit levels become active on the next bar. Preserve the previous
		// bracket if entryAtr is na, as the source's not na(entryAtr) guard does.
		if useRisk && position >= 0 && !math.IsNaN(entryAtr) {
			bracketPosition = position
			bracketATR = entryAtr
			reissuedFromSignal = (trades[position].Direction == "long" && signal.longEntry) || (trades[position].Direction == "short" && signal.shortEntry)
			if reissuedFromSignal && !pendingExit {
				bracket(&trades[position], entryAtr)
				trades[position].Relocks++
				reissuedFromSignal = false
			}
		}
	}
	return trades
}
func generatedBars(n int, seed int64) []Bar {
	bars := makeBars(n)
	rng := rand.New(rand.NewSource(seed))
	noise := func() float64 { return float64(rng.Float64()*2) - 1 }
	previous := 150.0
	trendBase := previous
	for i := range bars {
		phase := i % 1200
		vol, drift := .35, .04
		switch {
		case phase < 200:
			vol, drift = .15, .25
		case phase < 400:
			vol, drift = 2.5, -.05
		case phase < 600:
			vol, drift = .2, -.25
		case phase < 800:
			vol, drift = 4, .05
		case phase < 1000:
			vol, drift = .7, 0
		default:
			vol, drift = 1.5, .1
		}
		open := previous
		if i%97 == 0 {
			open += float64(float64(noise()*vol) * 6)
		}
		close := math.Max(10, open+drift+float64(noise()*vol))
		open = math.Max(10, open)
		high, low := math.Max(open, close)+float64(float64(rng.Float64()*vol)*1.5), math.Max(1, math.Min(open, close)-float64(float64(rng.Float64()*vol)*1.5))
		volume := 300.0 + float64(rng.Float64()*4000)
		if phase < 200 {
			volume += float64(rng.Float64() * 50_000_000)
		}
		if i%43 < 4 {
			volume *= 4
		}
		if phase >= 500 && phase < 800 {
			if phase == 500 {
				trendBase = previous
			}
			sign := 1.0
			if (i/1200)%2 == 1 {
				sign = -1
			}
			offset := float64(float64(phase-499) * .2)
			if phase == 690 {
				offset = 38 - .4
			}
			if phase == 691 {
				offset = 38 - .8
			}
			if phase == 692 {
				offset = 38 - 6
			}
			open = previous
			close = trendBase + float64(sign*offset)
			high = math.Max(open, close) + 1
			low = math.Min(open, close) - 1
			if sign > 0 {
				low = close - 10
			} else {
				high = close + 10
			}
			if phase >= 590 && phase <= 594 {
				volume = 1e8
				if sign > 0 {
					high = close + 60
				} else {
					low = close - 60
				}
			}
			if phase == 689 {
				volume = 1e8
				if sign > 0 {
					low = close - 40
				} else {
					high = close + 40
				}
			}
			if phase == 690 || phase == 691 {
				volume = 1
			}
			if phase == 692 {
				volume = 1e8
				high = close + 20
				low = close - 20
			}
		}
		if phase >= 800 && phase < 900 {
			// The SMA still contains the older low plateau while RSI has
			// decayed through the high plateau: a real no-turn Core setup.
			price := 100.0
			if phase >= 820 && phase < 854 {
				price = 1000
			}
			if phase == 854 || phase == 855 {
				price = 800
			}
			if (i/1200)%2 == 1 {
				price = 1100 - price
			}
			open = previous
			close = price
			high = math.Max(open, close) + 1
			low = math.Min(open, close) - 1
		}
		if phase >= 900 && phase < 950 {
			open, close, high, low = previous, previous, previous, previous
		}
		if phase >= 1000 {
			// A wide true-range pulse expires from Williams' 14-bar window
			// before these turns. ATR still permits two reversals, followed by
			// a target move. Alternate a reflected path to cover both sides.
			value := 1000.0
			switch {
			case phase >= 1120 && phase < 1135:
				value = 1000 - float64(phase-1119)
			case phase == 1135:
				value = 1100
			case phase == 1136:
				value = 300
			case phase == 1137:
				value = 1200
			case phase >= 1138:
				value = 4000
			}
			if (i/1200)%2 == 1 {
				value = 5000 - value
			}
			open = previous
			close = value
			high = math.Max(open, close) + 1
			low = math.Min(open, close) - 1
			if phase == 1100 {
				high = 100000
				low = 1
			}
		}
		bars[i].Open, bars[i].Close, bars[i].High, bars[i].Low, bars[i].Volume = open, close, high, low, volume
		previous = close
	}
	return bars
}
func fusionDefinition(t *testing.T) Definition {
	t.Helper()
	raw, err := os.ReadFile("testdata/fusion-core-v3.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func TestDifferentialScripts(t *testing.T) {
	for _, fusion := range []bool{false, true} {
		name := "core"
		if fusion {
			name = "fusion"
		}
		for _, defaults := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/defaults=%v", name, defaults), func(t *testing.T) {
				counts := map[string]int{}
				total, both, relocked := 0, 0, 0
				for seed := int64(1); seed <= 40; seed++ {
					bars := generatedBars(18000, seed)
					d := CoreV2()
					mult := 2.0
					if fusion {
						d = fusionDefinition(t)
						mult = 1.8
					}
					if !defaults {
						d.Params["requireTurn"] = false
						d.Params["useAtrRisk"] = false
						if fusion {
							d.Params["useExpFilter"] = false
						} else {
							d.Series[0].Expr = expr("sma", "close", "maLen")
						}
					}
					signals := refScript(bars, fusion, defaults, defaults, defaults)
					want := refTrades(bars, signals, mult, defaults)
					got, err := Evaluate(d, bars)
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got.Trades, want) {
						for i := range min(len(got.Trades), len(want)) {
							if !reflect.DeepEqual(got.Trades[i], want[i]) {
								g, _ := json.Marshal(got.Trades[i])
								w, _ := json.Marshal(want[i])
								t.Fatalf("seed=%d trade=%d\ngot %s\nwant %s", seed, i, g, w)
							}
						}
						t.Fatalf("seed=%d trades got=%d want=%d", seed, len(got.Trades), len(want))
					}
					for _, tr := range got.Trades {
						counts[tr.Direction+"/"+tr.ExitReason]++
						if tr.BothInBar {
							both++
						}
						if tr.Relocks > 0 {
							relocked++
						}
					}
					total += len(got.Trades)
				}
				// Risk-free, no-turn variants close on trend failure (Core) or
				// midpoint/trend failure (Fusion) before an opposite setup in
				// this fixture. They cannot have price-level exits or dual hits.
				// Defaults exercise rule/stop/target/reverse in both directions.
				expected := map[string]int{"rule": 3}
				if defaults {
					expected = map[string]int{"rule": 3, "stop": 3, "target": 3, "reverse": 3}
				}
				for _, direction := range []string{"long", "short"} {
					for _, reason := range []string{"rule", "stop", "target", "reverse"} {
						minimum := expected[reason]
						if counts[direction+"/"+reason] > 0 {
							minimum = max(minimum, 3)
						}
						if counts[direction+"/"+reason] < minimum {
							t.Errorf("coverage %s/%s=%d, need %d", direction, reason, counts[direction+"/"+reason], minimum)
						}
					}
				}
				if defaults && (both < 1 || relocked < 1) {
					t.Errorf("coverage both=%d relocked=%d", both, relocked)
				}
				if total < 10 {
					t.Errorf("only %d compared trades; need at least 10", total)
				}
				t.Logf("seeds=1..40 bars/seed=18000 trades=%d classes=%v both=%d relocked=%d", total, counts, both, relocked)
			})
		}
	}
}

// Project each result onto facts known before the cutoff. A formerly open trade
// may later acquire an exit, and a pending signal may later fill; neither can
// change a previously observed fill or a previously completed exit.
func knownTrades(trades []Trade, cutoff Bar) []Trade {
	out := []Trade{}
	for _, tr := range trades {
		if tr.FillTime == nil || !tr.FillTime.Before(cutoff.Time) {
			continue
		}
		if tr.ExitTime != nil && !tr.ExitTime.Before(cutoff.Time) {
			tr.ExitTime = nil
			tr.ExitPrice = nil
			tr.ExitReason = ""
			tr.BothInBar = false
		}
		if tr.ExitTime == nil {
			tr.RiskATR = tr.EntryATR
			tr.Stop = nil
			tr.Target = nil
			tr.Relocks = 0
		}
		out = append(out, tr)
	}
	return out
}
func TestNoLookaheadProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(518))
	for _, d := range []Definition{CoreV2(), fusionDefinition(t)} {
		bars := generatedBars(5300, 123)
		full, err := Evaluate(d, bars)
		if err != nil {
			t.Fatal(err)
		}
		for range 40 {
			n := 50 + rng.Intn(5000)
			prefix, err := Evaluate(d, bars[:n])
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(knownTrades(prefix.Trades, bars[n]), knownTrades(full.Trades, bars[n])) {
				t.Fatalf("history changed at prefix %d for %s", n, d.Name)
			}
			if p := prefix.State.Pending; p != nil && p.Action == "entry" {
				extended, err := Evaluate(d, bars[:n+1])
				if err != nil {
					t.Fatal(err)
				}
				last := extended.Trades[len(extended.Trades)-1]
				if !last.SignalTime.Equal(p.SignalTime) || !last.FillTime.Equal(bars[n].Time) || *last.FillPrice != bars[n].Open {
					t.Fatal("pending next-open fill changed")
				}
			}
		}
	}
}
