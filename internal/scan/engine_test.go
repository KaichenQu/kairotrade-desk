package scan

import (
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"
)

func inputs(t *testing.T) []Input {
	t.Helper()
	b, e := os.ReadFile("testdata/screens.json")
	if e != nil {
		t.Fatal(e)
	}
	var v []Input
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	return v
}
func TestFixtureScreensAndLevels(t *testing.T) {
	v := inputs(t)
	c, x := Evaluate(v[0])
	if x != nil || c == nil {
		t.Fatal(c, x)
	}
	if c.Entry != 40.37 || c.Stop != 38.49 || c.Target1 != 44.13 || c.NoChase != 41.58 || c.R != 1.88 || c.RPct != 4.66 || c.Setup != "A" || len(c.Sources) != 2 || c.Flags[0] != "earnings" {
		t.Fatalf("%+v", c)
	}
	if c, x = Evaluate(v[1]); c != nil || x == nil || x.Reason != "locked" {
		t.Fatal(c, x)
	}
	if c, x = Evaluate(v[2]); c != nil || x != nil {
		t.Fatal(c, x)
	}
	c, _ = Evaluate(v[3])
	if c == nil || c.Decimals != 3 || c.Entry != 3.127 || c.Stop != 3.05 || c.Target1 != 3.28 {
		t.Fatalf("%+v", c)
	}
	c, _ = Evaluate(v[4])
	if c == nil || c.Setup != "B" || c.MaxHoldDays != 15 || c.Stop != 9.75 {
		t.Fatalf("%+v", c)
	}
	v[0].MarketCap = nil
	c, _ = Evaluate(v[0])
	if c == nil || c.Setup != "B" || len(c.Sources) != 1 {
		t.Fatal(c)
	}
	v[0].SMA200 = 0
	c, _ = Evaluate(v[0])
	if c != nil {
		t.Fatal(c)
	}
}
func TestInvalidInputsAndBoundaries(t *testing.T) {
	base := inputs(t)[0]
	for _, mutate := range []func(*Input){func(v *Input) { v.ATR14 = 0 }, func(v *Input) { v.AvgVolume = 0 }, func(v *Input) { v.Today.Close = math.NaN() }, func(v *Input) { v.Today.Volume = math.Inf(1) }, func(v *Input) { v.Today.High = 1 }, func(v *Input) { v.Ticker = "" }, func(v *Input) { v.PreviousClose = 0 }} {
		v := base
		mutate(&v)
		c, x := Evaluate(v)
		if c != nil || x != nil {
			t.Fatal(c, x)
		}
	}
	v := base
	v.SMA200 = 0
	v.Today.VWAP = 0
	c, _ := Evaluate(v)
	if c != nil {
		t.Fatal(c)
	}
	cap := MomentumMinMarketCap
	v = base
	v.MarketCap = &cap
	v.SMA200 = 0
	c, _ = Evaluate(v)
	if c != nil {
		t.Fatal(c)
	}
	v = base
	v.ATR14 = 5
	c, _ = Evaluate(v)
	if c == nil || len(c.Flags) != 2 || c.Flags[1] != "wide_stop" {
		t.Fatal(c)
	}
	v = inputs(t)[4]
	v.SMA10 = 0.1
	v.SMA50 = 0.09
	v.SMA200 = 0.08
	v.Today.Open = 0.05
	v.Today.Low = 0.04
	v.ATR14 = 1
	c, _ = Evaluate(v)
	if c != nil {
		t.Fatal(c)
	}
	if roundHalfUp(1.005, 2) != 1.01 {
		t.Fatal("half-up")
	}
}
func TestHistoryAndOrdering(t *testing.T) {
	bars := []Bar{}
	day := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 200; i++ {
		close := 10 + float64(i)/10
		tr := 2.0
		if i%2 == 1 {
			tr = 4
		}
		bars = append(bars, Bar{Time: day.AddDate(0, 0, i-200), Open: close, High: close + tr/2, Low: close - tr/2, Close: close, Volume: 500000 + 1000*float64(i)})
	}
	in := WithHistory(Input{Today: Bar{Open: 30, High: 31.2, Low: 29.2, Close: 30.2, Volume: 1e7}}, bars)
	// Seed 3; 93 (TR=4, TR=2) pairs: pair fixed point 80/27, decay (13/14)^186.
	wantATR := 80.0/27 + (3-80.0/27)*math.Pow(13.0/14, 186)
	if math.Abs(in.AvgVolume-684500) > 1e-8 || math.Abs(in.ATR14-wantATR) > 1e-12 || math.Abs(in.SMA10-29.57) > 1e-12 || math.Abs(in.SMA50-27.554) > 1e-12 || math.Abs(in.SMA200-20.051) > 1e-12 || in.PreviousClose != 29.9 {
		t.Fatal(in, wantATR)
	}
	if WithHistory(Input{Today: in.Today}, bars[:20]).ATR14 != 0 {
		t.Fatal("short history")
	}
	bars[0].High = 0
	if WithHistory(Input{Today: in.Today}, bars).ATR14 != 0 {
		t.Fatal("invalid history")
	}
	if WithHistory(Input{}, bars).ATR14 != 0 {
		t.Fatal("missing today")
	}
	r := emptyResult()
	v := inputs(t)
	r.add(v[1])
	r.add(v[4])
	for i := 0; i < 25; i++ {
		a := v[0]
		a.Ticker = string(rune('A' + i))
		a.Today.Volume += float64(i) * 1e6
		r.add(a)
	}
	if len(r.Candidates) != 20 || r.Candidates[0].Ticker != "Y" || len(r.Excluded) != 1 || r.OptionsFlow.Enabled {
		t.Fatal(r)
	}
	rows := []Candidate{{Setup: "B", RVOL: 1, Ticker: "Z"}, {Setup: "A", RVOL: 1, Ticker: "Z"}, {Setup: "A", RVOL: 1, Ticker: "A"}}
	sortCandidates(rows)
	if rows[0].Ticker != "A" || rows[2].Setup != "B" {
		t.Fatal(rows)
	}
}

func TestTTEKATRFromVaryingBars(t *testing.T) {
	raw, err := os.ReadFile("testdata/ttek-bars.json")
	if err != nil {
		t.Fatal(err)
	}
	var bars []Bar
	if err = json.Unmarshal(raw, &bars); err != nil {
		t.Fatal(err)
	}
	// Seed is 1.5. Fifteen TR=1 updates give 1 + .5*(13/14)^15.
	// The final fixture TR makes prior ATR (1.2535*14 - 3.245)/13; today's TR is 3.245.
	in := WithHistory(inputs(t)[0], bars)
	if math.Abs(in.ATR14-1.2535) > 1e-12 || in.AvgVolume != 977500 {
		t.Fatal(in)
	}
	c, _ := Evaluate(in)
	if c == nil || c.Entry != 40.37 || c.Stop != 38.49 || c.Target1 != 44.13 {
		t.Fatal(c)
	}
}
func TestEveryEngineFixtureSurvivorPassesPrefilter(t *testing.T) {
	for _, in := range inputs(t) {
		if c, _ := Evaluate(in); c != nil && !Prefilter(in.Today) {
			t.Fatal(in.Ticker)
		}
	}
	// A gap-up red candle can qualify momentum without satisfying reclaim.
	in := inputs(t)[0]
	in.Today.Open = 40.2
	if !Prefilter(in.Today) {
		t.Fatal("gap-up momentum lost")
	}
	b := in.Today
	b.Volume = 499999
	if Prefilter(b) {
		t.Fatal("low volume")
	}
	b = in.Today
	b.VWAP = 41
	b.Open = b.Close
	if Prefilter(b) {
		t.Fatal("neither scan")
	}
	r := emptyResult()
	locked := inputs(t)[1]
	for i := 0; i < 100; i++ {
		r.add(locked)
	}
	if len(r.Excluded) != 50 || r.ExcludedCounts["locked"] != 100 {
		t.Fatal(r)
	}
}
