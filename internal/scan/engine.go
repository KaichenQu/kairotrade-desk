package scan

import (
	"math"
	"sort"
	"time"
)

type Bar struct {
	Time   time.Time `json:"t"`
	Open   float64   `json:"o"`
	High   float64   `json:"h"`
	Low    float64   `json:"l"`
	Close  float64   `json:"c"`
	Volume float64   `json:"v"`
	VWAP   float64   `json:"vw"`
}

type Input struct {
	Ticker          string   `json:"ticker"`
	Name            string   `json:"name"`
	Today           Bar      `json:"today"`
	PreviousClose   float64  `json:"previousClose"`
	AvgVolume       float64  `json:"avgVolume"`
	ATR14           float64  `json:"atr14"`
	SMA10           float64  `json:"sma10"`
	SMA50           float64  `json:"sma50"`
	SMA200          float64  `json:"sma200"`
	MarketCap       *float64 `json:"marketCap"`
	Earnings        bool     `json:"earnings"`
	MinuteAggregate bool     `json:"minuteAggregate"`
}

type Candidate struct {
	Ticker      string   `json:"ticker"`
	Name        string   `json:"name"`
	Setup       string   `json:"setup"`
	Sources     []string `json:"sources"`
	Price       float64  `json:"price"`
	ChangePct   float64  `json:"changePct"`
	RVOL        float64  `json:"rvol"`
	Entry       float64  `json:"entry"`
	NoChase     float64  `json:"noChase"`
	Stop        float64  `json:"stop"`
	R           float64  `json:"r"`
	RPct        float64  `json:"rPct"`
	Target1     float64  `json:"target1"`
	MaxHoldDays int      `json:"maxHoldDays"`
	Flags       []string `json:"flags"`
	Decimals    int      `json:"decimals"`
	Input       Input    `json:"-"`
}

type Excluded struct {
	Ticker string `json:"ticker"`
	Reason string `json:"reason"`
}
type OptionsFlow struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason,omitempty"`
}
type Coverage struct {
	MarketCapLookups int `json:"marketCapLookups"`
	MarketCapSkipped int `json:"marketCapSkipped"`
}

type Result struct {
	Coverage       Coverage       `json:"coverage"`
	Feed           string         `json:"feed"`
	Candidates     []Candidate    `json:"candidates"`
	Excluded       []Excluded     `json:"excluded"`
	ExcludedCounts map[string]int `json:"excludedCounts"`
	OptionsFlow    OptionsFlow    `json:"optionsFlow"`
}

func emptyResult() Result {
	return Result{Candidates: []Candidate{}, Excluded: []Excluded{}, OptionsFlow: OptionsFlow{OptionsFlowEnabled, OptionsFlowReason}, ExcludedCounts: map[string]int{}}
}
func positive(x float64) bool    { return x > 0 && !math.IsInf(x, 0) && !math.IsNaN(x) }
func validVolume(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
func validBar(b Bar) bool {
	return positive(b.Open) && positive(b.High) && positive(b.Low) && positive(b.Close) && b.Low <= math.Min(b.Open, b.Close) && b.High >= math.Max(b.Open, b.Close) && validVolume(b.Volume)
}

// Evaluate leaves absent inputs absent. The two scans can independently qualify a symbol.
func Evaluate(in Input) (*Candidate, *Excluded) {
	b := in.Today
	if in.Ticker == "" || !validBar(b) || !positive(in.PreviousClose) || !positive(in.AvgVolume) || !positive(in.ATR14) {
		return nil, nil
	}
	if in.ATR14/b.Close < MinATRRatio {
		return nil, &Excluded{in.Ticker, "locked"}
	}
	rvol, change := b.Volume/in.AvgVolume, (b.Close/in.PreviousClose-1)*100
	sources := []string{}
	if momentumBeforeCap(in) && in.MarketCap != nil && positive(*in.MarketCap) && *in.MarketCap > MomentumMinMarketCap {
		sources = append(sources, "momentum")
	}
	if b.Close >= ReclaimMinPrice && in.AvgVolume >= MinAverageVolume && rvol >= ReclaimMinRVOL && positive(in.SMA200) && in.SMA10 >= in.SMA50 && in.SMA50 >= in.SMA200 && b.Open < in.SMA10 && b.Close >= in.SMA10 {
		sources = append(sources, "sma_reclaim")
	}
	if len(sources) == 0 {
		return nil, nil
	}
	setup, hold := "B", ReclaimHoldDays
	entry := b.High * EntryMultiplier
	stop := math.Min(b.Low, in.SMA10) - ReclaimATRStop*in.ATR14
	if sources[0] == "momentum" {
		setup, hold = "A", MomentumHoldDays
		stop = math.Max(b.Low, entry-MomentumATRStop*in.ATR14)
	}
	risk := entry - stop
	if !positive(stop) || !positive(risk) {
		return nil, nil
	}
	riskPct := risk / entry * 100
	flags := []string{}
	if in.MinuteAggregate {
		flags = append(flags, "minute_aggregate")
	}
	if in.Earnings {
		flags = append(flags, "earnings")
	}
	if riskPct > WideStopPercent {
		flags = append(flags, "wide_stop")
	}
	decimals := 2
	if b.Close < 5 {
		decimals = 3
	}
	round := func(v float64) float64 { return roundHalfUp(v, decimals) }
	return &Candidate{Ticker: in.Ticker, Name: in.Name, Setup: setup, Sources: sources, Price: b.Close, ChangePct: change, RVOL: rvol, Entry: round(entry), NoChase: round(b.High + in.ATR14), Stop: round(stop), R: round(risk), RPct: roundHalfUp(riskPct, 2), Target1: round(entry + TargetRiskMultiple*risk), MaxHoldDays: hold, Flags: flags, Decimals: decimals, Input: in}, nil
}
func roundHalfUp(value float64, decimals int) float64 {
	scale := math.Pow10(decimals)
	return math.Floor(value*scale+0.5+1e-9) / scale
}
func sortCandidates(rows []Candidate) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Setup != rows[j].Setup {
			return rows[i].Setup < rows[j].Setup
		}
		if rows[i].RVOL != rows[j].RVOL {
			return rows[i].RVOL > rows[j].RVOL
		}
		return rows[i].Ticker < rows[j].Ticker
	})
}
func (r *Result) add(in Input) {
	c, x := Evaluate(in)
	if x != nil {
		if r.ExcludedCounts == nil {
			r.ExcludedCounts = map[string]int{}
		}
		r.ExcludedCounts[x.Reason]++
		if len(r.Excluded) < MaxExcluded {
			r.Excluded = append(r.Excluded, *x)
		}
	}
	if c != nil {
		replaced := false
		for i := range r.Candidates {
			if r.Candidates[i].Ticker == c.Ticker {
				r.Candidates[i] = *c
				replaced = true
				break
			}
		}
		if !replaced {
			r.Candidates = append(r.Candidates, *c)
		}
		sortCandidates(r.Candidates)
		if len(r.Candidates) > MaxCandidates {
			r.Candidates = r.Candidates[:MaxCandidates]
		}
	}
}

// WithHistory uses completed sessions for average volume; SMA and Wilder ATR include today's bar.
func WithHistory(in Input, history []Bar) Input {
	in.PreviousClose, in.AvgVolume, in.ATR14, in.SMA10, in.SMA50, in.SMA200 = 0, 0, 0, 0, 0, 0
	if !validBar(in.Today) {
		return in
	}
	bars := append([]Bar(nil), history...)
	sort.Slice(bars, func(i, j int) bool { return bars[i].Time.Before(bars[j].Time) })
	for i, b := range bars {
		if !validBar(b) || (i > 0 && !b.Time.After(bars[i-1].Time)) {
			return in
		}
	}
	if len(bars) < VolumePeriod {
		return in
	}
	in.PreviousClose = bars[len(bars)-1].Close
	for _, b := range bars[len(bars)-VolumePeriod:] {
		in.AvgVolume += b.Volume
	}
	in.AvgVolume /= VolumePeriod
	all := append(bars, in.Today)
	sma := func(n int) float64 {
		if len(all) < n {
			return 0
		}
		v := 0.0
		for _, b := range all[len(all)-n:] {
			v += b.Close
		}
		return v / float64(n)
	}
	in.SMA10, in.SMA50, in.SMA200 = sma(ShortSMAPeriod), sma(MediumSMAPeriod), sma(LongSMAPeriod)
	atr := 0.0
	for i := 1; i < len(all); i++ {
		tr := math.Max(all[i].High-all[i].Low, math.Max(math.Abs(all[i].High-all[i-1].Close), math.Abs(all[i].Low-all[i-1].Close)))
		if i <= ATRPeriod {
			atr += tr
			if i == ATRPeriod {
				atr /= ATRPeriod
			}
		} else {
			atr = (atr*(ATRPeriod-1) + tr) / ATRPeriod
		}
	}
	in.ATR14 = atr
	return in
}

func momentumBeforeCap(in Input) bool {
	b := in.Today
	return b.Close >= MomentumMinPrice && b.Close <= MomentumMaxPrice && in.AvgVolume >= MinAverageVolume && b.Volume/in.AvgVolume >= MomentumMinRVOL && positive(in.PreviousClose) && (b.Close/in.PreviousClose-1)*100 >= MomentumMinChange && positive(b.VWAP) && b.Close > b.VWAP && positive(in.ATR14) && in.ATR14/b.Close >= MinATRRatio
}
