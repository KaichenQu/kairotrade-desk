package strategy

import (
	"fmt"
	"math"
	"time"
)

type Bar struct {
	Time   time.Time `json:"time"`
	Open   float64   `json:"open"`
	High   float64   `json:"high"`
	Low    float64   `json:"low"`
	Close  float64   `json:"close"`
	Volume float64   `json:"volume"`
}

// Trade keeps EntryATR immutable. RiskATR starts at EntryATR and changes only
// when enabled risk is reissued. Stop and Target are the latest bracket,
// published at a close for the next bar; exited trades retain their last levels.
type Trade struct {
	Direction  string     `json:"direction"`
	SignalTime time.Time  `json:"signal_time"`
	FillTime   *time.Time `json:"fill_time,omitempty"`
	FillPrice  *float64   `json:"fill_price,omitempty"`
	RiskATR    *float64   `json:"risk_atr,omitempty"`
	EntryATR   *float64   `json:"entry_atr,omitempty"`
	Relocks    int        `json:"relocks"`
	Stop       *float64   `json:"stop,omitempty"`
	Target     *float64   `json:"target,omitempty"`
	ExitTime   *time.Time `json:"exit_time,omitempty"`
	ExitPrice  *float64   `json:"exit_price,omitempty"`
	ExitReason string     `json:"exit_reason,omitempty"`
	BothInBar  bool       `json:"both_in_bar"`
}

// Pending is a next-open market action. Entry levels use the signal close;
// ATR is the entry signal's ATR. Exit actions leave ATR and levels absent.
type Pending struct {
	Action         string    `json:"action"`
	Direction      string    `json:"direction"`
	SignalTime     time.Time `json:"signal_time"`
	ReferencePrice float64   `json:"reference_price"`
	ATR            *float64  `json:"atr,omitempty"`
	Stop           *float64  `json:"stop,omitempty"`
	Target         *float64  `json:"target,omitempty"`
}
type State struct {
	Status  string   `json:"status"` // flat, pending, open
	Open    *Trade   `json:"open,omitempty"`
	Pending *Pending `json:"pending,omitempty"`
}
type Result struct {
	Trades []Trade        `json:"trades"` // filled trades, including the open trade
	State  State          `json:"state"`
	Series map[string]any `json:"series"` // number, boolean, or null for numeric na
	Warmup int            `json:"warmup"`
	Stable int            `json:"stable"`
}

type value struct {
	n       float64
	b       bool
	boolean bool
}

func num(n float64) value {
	if math.IsInf(n, 0) {
		n = math.NaN()
	}
	return value{n: n}
}
func boolean(b bool) value { return value{b: b, boolean: true} }
func (v value) display() any {
	if v.boolean {
		return v.b
	}
	if math.IsNaN(v.n) {
		return nil
	}
	return v.n
}
func fromLiteral(x any) value {
	if b, ok := x.(bool); ok {
		return boolean(b)
	}
	return num(x.(float64))
}
func missing(t string) value {
	if t == "boolean" {
		return boolean(false)
	}
	return num(math.NaN())
}

type node struct {
	op, name string
	literal  value
	args     []*node
	length   int
	avg      average
	win      window
	rsi      relativeStrength
}

func compile(d Definition, x Expr) *node {
	if name, ok := x.(string); ok {
		if p, ok := d.Params[name]; ok {
			return &node{op: "literal", literal: fromLiteral(p)}
		}
		return &node{op: "name", name: name}
	}
	a, ok := x.([]any)
	if !ok {
		return &node{op: "literal", literal: fromLiteral(x)}
	}
	n := &node{op: a[0].(string)}
	if n.op == "prev" {
		n.name = a[1].(string)
		n.length = int(a[2].(float64))
		return n
	}
	end := len(a)
	switch n.op {
	case "atr", "ema", "sma", "rma", "rsi", "highest", "lowest":
		n.length = int(static(d, a[end-1]).(float64))
		end--
	}
	for _, a := range a[1:end] {
		n.args = append(n.args, compile(d, a))
	}
	return n
}

type evaluator struct {
	d       Definition
	bars    []Bar
	history map[string][]value
	types   map[string]string
	i       int
}

func (e *evaluator) named(name string, i int) value {
	if i < 0 {
		return missing(e.types[name])
	}
	if p, ok := e.d.Params[name]; ok {
		return fromLiteral(p)
	}
	b := e.bars[i]
	switch name {
	case "open":
		return num(b.Open)
	case "high":
		return num(b.High)
	case "low":
		return num(b.Low)
	case "close":
		return num(b.Close)
	case "volume":
		return num(b.Volume)
	}
	return e.history[name][i]
}
func (e *evaluator) eval(n *node) value {
	switch n.op {
	case "literal":
		return n.literal
	case "name":
		return e.named(n.name, e.i)
	case "prev":
		return e.named(n.name, e.i-n.length)
	case "atr":
		var previous *Bar
		if e.i > 0 {
			previous = &e.bars[e.i-1]
		}
		return num(n.avg.next(trueRange(e.bars[e.i], previous), n.length, false))
	}
	// Pine v6 uses lazy boolean and ternary evaluation:
	// https://www.tradingview.com/pine-script-docs/migration-guides/to-pine-version-6/#lazy-evaluation-of-conditions
	// Indicator calls that must run every bar belong in preceding named series.
	switch n.op {
	case "if":
		if e.eval(n.args[0]).b {
			return e.eval(n.args[1])
		}
		return e.eval(n.args[2])
	case "and":
		return boolean(e.eval(n.args[0]).b && e.eval(n.args[1]).b)
	case "or":
		return boolean(e.eval(n.args[0]).b || e.eval(n.args[1]).b)
	}
	a := e.eval(n.args[0])
	var b value
	if len(n.args) > 1 {
		b = e.eval(n.args[1])
	}
	switch n.op {
	case "not":
		return boolean(!a.b)
	case "na":
		return boolean(math.IsNaN(a.n))
	case "ema", "rma":
		return num(n.avg.next(a.n, n.length, n.op == "ema"))
	case "sma", "highest", "lowest":
		return num(n.win.next(a.n, n.length, n.op))
	case "rsi":
		return num(n.rsi.next(a.n, n.length))
	case "abs":
		return num(math.Abs(a.n))
	case "max":
		return num(math.Max(a.n, b.n))
	case "min":
		return num(math.Min(a.n, b.n))
	case "+":
		return num(a.n + b.n)
	case "-":
		return num(a.n - b.n)
	case "*":
		return num(float64(a.n * b.n))
	case "/":
		if b.n == 0 {
			return num(math.NaN())
		}
		return num(a.n / b.n)
	}
	// Pine v6 comparisons involving numeric na are false, including !=:
	// https://www.tradingview.com/pine-script-docs/language/operators/#comparison-operators
	// https://www.tradingview.com/pine-script-docs/migration-guides/to-pine-version-6/#boolean-values-cannot-be-na
	if !a.boolean && (math.IsNaN(a.n) || math.IsNaN(b.n)) {
		return boolean(false)
	}
	// https://www.tradingview.com/pine-script-docs/language/type-system/#float
	// Pine rounds float comparison operands to nine fractional digits.
	if !a.boolean {
		a.n = pineComparisonNumber(a.n)
		b.n = pineComparisonNumber(b.n)
	}
	switch n.op {
	case ">":
		return boolean(a.n > b.n)
	case ">=":
		return boolean(a.n >= b.n)
	case "<":
		return boolean(a.n < b.n)
	case "<=":
		return boolean(a.n <= b.n)
	case "==":
		if a.boolean {
			return boolean(a.b == b.b)
		}
		return boolean(a.n == b.n)
	default:
		if a.boolean {
			return boolean(a.b != b.b)
		}
		return boolean(a.n != b.n)
	}
}

func pineComparisonNumber(x float64) float64 {
	// Above this magnitude binary64 already has fewer than nine fractional
	// digits; avoiding the multiplication also keeps finite values finite.
	if math.Abs(x) >= 1<<23 {
		return x
	}
	return math.Floor(float64(x*1e9)+0.5) / 1e9
}

func positive(x float64) bool { return x > 0 && !math.IsInf(x, 0) && !math.IsNaN(x) }

// Mirrors scan.validBar without coupling this pure package to scan.
func validBar(b Bar) bool {
	return positive(b.Open) && positive(b.High) && positive(b.Low) && positive(b.Close) && b.Low <= math.Min(b.Open, b.Close) && b.High >= math.Max(b.Open, b.Close) && b.Volume >= 0 && !math.IsInf(b.Volume, 0) && !math.IsNaN(b.Volume)
}
func pointer(x float64) *float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return nil
	}
	return &x
}
func levels(d Definition, direction string, price float64, atr *float64) (*float64, *float64, error) {
	if d.Risk == nil || atr == nil {
		return nil, nil, nil
	}
	r := d.Risk
	if r.Enabled != nil && !static(d, r.Enabled).(bool) {
		return nil, nil, nil
	}
	distance := float64(*atr * static(d, r.StopMultiplier).(float64))
	reward := float64(distance * static(d, r.RewardRisk).(float64))
	if direction == "short" {
		distance = -distance
		reward = -reward
	}
	stop, target := pointer(price-distance), pointer(price+reward)
	// An overflowing leg must not silently disable the other valid leg.
	if stop == nil || target == nil {
		return nil, nil, fmt.Errorf("non-finite risk levels")
	}
	return stop, target, nil
}

func relocksRisk(d Definition) bool {
	return d.Risk != nil && (d.Risk.Enabled == nil || static(d, d.Risk.Enabled).(bool)) && d.Risk.RelockOnSignal != nil && static(d, d.Risk.RelockOnSignal).(bool)
}

// Evaluate validates before running and does not change def or bars. Bar times
// are their opening timestamps; a signal is known only after that bar closes.
// Next-open fill/reversal and strategy.close defaults follow:
// https://www.tradingview.com/pine-script-reference/v6/#fun_strategy.entry
// https://www.tradingview.com/pine-script-reference/v6/#fun_strategy.close
// https://www.tradingview.com/pine-script-docs/concepts/strategies/#broker-emulator
func Evaluate(d Definition, bars []Bar) (Result, error) {
	return evaluateStored(d, bars, nil)
}

// Stored open brackets govern replay too; recomputed ATR must not manufacture exits.
func evaluateStored(d Definition, bars []Bar, existing []Signal) (Result, error) {
	validation := Validate(d)
	if !validation.OK() {
		return Result{}, validation
	}
	for i, b := range bars {
		if !validBar(b) || b.Time.IsZero() {
			return Result{}, fmt.Errorf("invalid bar %d", i)
		}
		if i > 0 && !b.Time.After(bars[i-1].Time) {
			return Result{}, fmt.Errorf("unordered bar %d", i)
		}
	}
	e := evaluator{d: d, bars: bars, history: map[string][]value{}, types: map[string]string{}}
	roots := make([]*node, len(d.Series))
	for i, s := range d.Series {
		roots[i] = compile(d, s.Expr)
		e.types[s.Name] = s.Type
		e.history[s.Name] = make([]value, 0, len(bars))
	}
	for p := range prices {
		e.types[p] = "number"
	}
	for p, x := range d.Params {
		e.types[p] = literalType(x)
	}
	sides := map[string][2]*node{}
	for _, s := range []struct {
		name string
		side *Side
	}{{"long", d.Long}, {"short", d.Short}} {
		if s.side != nil {
			sides[s.name] = [2]*node{compile(d, s.side.Entry), compile(d, s.side.Exit)}
		}
	}
	result := Result{Trades: []Trade{}, State: State{Status: "flat"}, Series: map[string]any{}, Warmup: validation.Warmup, Stable: validation.Stable}
	riskEnabled := d.Risk != nil && (d.Risk.Enabled == nil || static(d, d.Risk.Enabled).(bool))
	relocking := relocksRisk(d)
	stored := map[string]Signal{}
	for _, r := range existing {
		if r.Status == "open" {
			r.Symbol = ""
			stored[signalKey(r)] = r
		}
	}
	var through *time.Time
	frozen := false
	current := -1
	var pending *Pending
	closeTrade := func(b Bar, price float64, reason string, both bool) {
		t := &result.Trades[current]
		stamp := b.Time
		t.ExitTime = &stamp
		t.ExitPrice = pointer(price)
		t.ExitReason = reason
		t.BothInBar = both
		current = -1
		frozen = false
		through = nil
	}
	for i, b := range bars {
		e.i = i
		if pending != nil {
			if current >= 0 {
				reason := "rule"
				if pending.Action == "entry" {
					reason = "reverse"
				}
				closeTrade(b, b.Open, reason, false)
			}
			if pending.Action == "entry" {
				stop, target, err := levels(d, pending.Direction, b.Open, pending.ATR)
				if err != nil {
					return Result{}, fmt.Errorf("risk levels at fill bar %d: %w", i, err)
				}
				frozen = false
				unknownPublication := false
				key := signalKey(Signal{Direction: pending.Direction, SignalAt: pending.SignalTime.Add(30 * time.Minute)})
				if r, ok := stored[key]; ok && stop != nil && target != nil {
					through = r.replayThrough
					// Relocking needs a processed-bar boundary so later brackets are never applied retrospectively.
					unknownPublication = relocking && through == nil
					if r.StopPrice != nil {
						stop = r.StopPrice
					}
					if r.TargetPrice != nil {
						target = r.TargetPrice
					}
					frozen = r.StopPrice != nil || r.TargetPrice != nil
				}
				if unknownPublication {
					stop, target = nil, nil
				}
				stamp := b.Time
				result.Trades = append(result.Trades, Trade{Direction: pending.Direction, SignalTime: pending.SignalTime, FillTime: &stamp, FillPrice: pointer(b.Open), RiskATR: pending.ATR, EntryATR: pending.ATR, Stop: stop, Target: target})
				current = len(result.Trades) - 1
				if unknownPublication {
					return result, nil
				}
			}
			pending = nil
		}
		historical := frozen && relocking && through != nil && !b.Time.Add(30*time.Minute).After(*through)
		if current >= 0 && !historical {
			t := result.Trades[current]
			if t.Stop != nil && t.Target != nil {
				stopHit, targetHit := b.Low <= *t.Stop, b.High >= *t.Target
				stopGap, targetGap := b.Open <= *t.Stop, b.Open >= *t.Target
				if t.Direction == "short" {
					stopHit, targetHit = b.High >= *t.Stop, b.Low <= *t.Target
					stopGap, targetGap = b.Open >= *t.Stop, b.Open <= *t.Target
				}
				// Use the stop whenever both levels are
				// spanned, including a target-side gap that later reaches the stop.
				switch {
				case stopHit && targetHit:
					price := *t.Stop
					if stopGap {
						price = b.Open
					}
					closeTrade(b, price, "stop", true)
				case stopGap:
					closeTrade(b, b.Open, "stop", stopHit && targetHit)
				case targetGap:
					closeTrade(b, b.Open, "target", false)
				case stopHit:
					closeTrade(b, *t.Stop, "stop", targetHit)
				case targetHit:
					closeTrade(b, *t.Target, "target", false)
				}
			}
		}
		for j, s := range d.Series {
			e.history[s.Name] = append(e.history[s.Name], e.eval(roots[j]))
		}
		entry, exit := "", false
		for _, direction := range []string{"long", "short"} {
			if nodes, ok := sides[direction]; ok {
				enter := e.eval(nodes[0]).b
				leave := e.eval(nodes[1]).b
				if enter {
					entry = direction
				}
				if current >= 0 && result.Trades[current].Direction == direction {
					exit = leave
				}
			}
		}
		if historical && b.Time.Add(30*time.Minute).Before(*through) {
			entry, exit = "", false
		}
		newEntry := entry != "" && (current < 0 || result.Trades[current].Direction != entry)
		willRelock := !historical && riskEnabled && !exit && entry != "" && current >= 0 && result.Trades[current].Direction == entry && relocking
		var atr *float64
		if (newEntry || willRelock) && d.Risk != nil {
			atr = pointer(e.named(d.Risk.ATR, i).n)
			if atr != nil && *atr < 0 {
				return Result{}, fmt.Errorf("negative risk ATR at bar %d", i)
			}
		}
		if willRelock && atr != nil {
			// The old bracket has already been checked against this bar. Publish
			// the re-issued bracket at its close; it governs the following bar.
			trade := &result.Trades[current]
			stop, target, err := levels(d, entry, *trade.FillPrice, atr)
			if err != nil {
				return Result{}, fmt.Errorf("risk levels at relock signal bar %d: %w", i, err)
			}
			trade.RiskATR = atr
			trade.Stop = stop
			trade.Target = target
			trade.Relocks++
		}
		if newEntry {
			stop, target, err := levels(d, entry, b.Close, atr)
			if err != nil {
				return Result{}, fmt.Errorf("risk levels at signal bar %d: %w", i, err)
			}
			pending = &Pending{Action: "entry", Direction: entry, SignalTime: b.Time, ReferencePrice: b.Close, ATR: atr, Stop: stop, Target: target}
		} else if exit && current >= 0 {
			pending = &Pending{Action: "exit", Direction: result.Trades[current].Direction, SignalTime: b.Time, ReferencePrice: b.Close}
		}
	}
	for _, s := range d.Series {
		result.Series[s.Name] = missing(s.Type).display()
		if len(bars) > 0 {
			result.Series[s.Name] = e.history[s.Name][len(bars)-1].display()
		}
	}
	if current >= 0 {
		t := result.Trades[current]
		result.State.Status = "open"
		result.State.Open = &t
	}
	if pending != nil {
		result.State.Status = "pending"
		result.State.Pending = pending
	}
	return result, nil
}
