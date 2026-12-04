package strategy

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func makeBars(n int) []Bar {
	bars := make([]Bar, n)
	start := time.Date(2026, 1, 5, 14, 30, 0, 0, time.UTC)
	for i := range bars {
		bars[i] = Bar{Time: start.Add(time.Duration(i) * 30 * time.Minute), Open: 100, High: 101, Low: 99, Close: 100, Volume: 1000}
	}
	return bars
}
func testRisk(d *Definition) {
	d.Series = []Series{{"atrValue", "number", float64(2)}}
	d.Risk = &Risk{ATR: "atrValue", StopMultiplier: float64(1), RewardRisk: float64(2)}
}
func signalAtFirst(d *Definition) { d.Long.Entry = expr("na", expr("prev", "close", float64(1))) }
func TestPositionTransitions(t *testing.T) {
	tests := []struct {
		name                  string
		short                 bool
		open, high, low, want float64
		reason                string
		both                  bool
	}{
		{"long stop gap", false, 95, 97, 94, 95, "stop", false},
		{"long target gap", false, 107, 108, 106, 107, "target", false},
		{"long both", false, 100, 105, 97, 98, "stop", true},
		{"long stop", false, 100, 101, 97, 98, "stop", false},
		{"long target", false, 100, 105, 99, 104, "target", false},
		{"short stop gap", true, 105, 106, 104, 105, "stop", false},
		{"short target gap", true, 95, 96, 94, 95, "target", false},
		{"short both", true, 100, 103, 95, 102, "stop", true},
		{"short stop", true, 100, 103, 99, 102, "stop", false},
		{"short target", true, 100, 101, 95, 96, "target", false},
		{"target gap spans both conservative", false, 105, 106, 97, 98, "stop", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := simple()
			signalAtFirst(&d)
			testRisk(&d)
			if tt.short {
				d.Short = d.Long
				d.Long = nil
			}
			bars := makeBars(3)
			bars[2].Open = tt.open
			bars[2].Close = tt.open
			bars[2].High = tt.high
			bars[2].Low = tt.low
			r, err := Evaluate(d, bars)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Trades) != 1 {
				t.Fatal(r)
			}
			trade := r.Trades[0]
			if trade.ExitReason != tt.reason || trade.BothInBar != tt.both || *trade.ExitPrice != tt.want || *trade.FillPrice != 100 || !trade.FillTime.Equal(bars[1].Time) || !trade.ExitTime.Equal(bars[2].Time) || *trade.RiskATR != 2 {
				t.Fatalf("bad trade: %+v", trade)
			}
			if r.State.Status != "flat" {
				t.Fatal(r.State)
			}
		})
	}
}
func TestFillBarAndATRLock(t *testing.T) {
	d := simple()
	signalAtFirst(&d)
	d.Series = []Series{{"atrValue", "number", "close"}}
	d.Risk = &Risk{ATR: "atrValue", StopMultiplier: float64(.02), RewardRisk: float64(2)}
	bars := makeBars(3)
	bars[1].Open = 110
	bars[1].Close = 110
	bars[1].High = 111
	bars[1].Low = 109
	bars[2].Open = 110
	bars[2].Close = 110
	bars[2].High = 112
	bars[2].Low = 108
	r, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	tr := r.Trades[0]
	if *tr.FillPrice != 110 || *tr.RiskATR != 100 || *tr.Stop != 108 || *tr.Target != 114 || tr.ExitReason != "stop" {
		t.Fatal(tr)
	}
	bars = bars[:2]
	bars[1].Low = 107
	r, err = Evaluate(d, bars)
	if err != nil || r.Trades[0].ExitReason != "stop" {
		t.Fatalf("fill-bar stop: %+v %v", r, err)
	}
}
func TestRulesReversalAndPyramiding(t *testing.T) {
	d := simple()
	signalAtFirst(&d)
	d.Short = &Side{Entry: expr("==", "close", float64(101)), Exit: expr("==", "close", float64(102))}
	bars := makeBars(5)
	bars[1].Close = 101
	bars[1].High = 102
	bars[3].Close = 102
	bars[3].High = 103
	r, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Trades) != 2 || r.Trades[0].ExitReason != "reverse" || r.Trades[1].ExitReason != "rule" || r.Trades[1].Direction != "short" || !r.Trades[0].ExitTime.Equal(bars[2].Time) || !r.Trades[1].ExitTime.Equal(bars[4].Time) {
		t.Fatalf("%+v", r.Trades)
	}
	d = simple()
	d.Long.Entry = true
	testRisk(&d)
	r, err = Evaluate(d, makeBars(5))
	if err != nil || len(r.Trades) != 1 || r.State.Status != "open" || *r.State.Open.RiskATR != 2 {
		t.Fatalf("pyramiding: %+v %v", r, err)
	}
	d.Long.Exit = true
	r, err = Evaluate(d, makeBars(5))
	if err != nil || r.Trades[0].ExitReason != "rule" {
		t.Fatalf("long rule: %+v %v", r, err)
	}
	d.Short = &Side{Entry: true, Exit: false}
	d.Long.Exit = false
	r, err = Evaluate(d, makeBars(2))
	if err != nil || r.Trades[0].Direction != "short" {
		t.Fatalf("simultaneous entries: %+v %v", r, err)
	}
}
func TestPendingAndMissingData(t *testing.T) {
	d := simple()
	signalAtFirst(&d)
	testRisk(&d)
	bars := makeBars(1)
	r, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	p := r.State.Pending
	if len(r.Trades) != 0 || r.State.Status != "pending" || p == nil || p.ReferencePrice != 100 || *p.Stop != 98 || *p.Target != 104 {
		t.Fatal(r)
	}
	bars = makeBars(4)
	d.Long.Entry = expr("==", "close", float64(102))
	bars[3].Close = 102
	bars[3].High = 103
	r, err = Evaluate(d, bars)
	if err != nil || !r.State.Pending.SignalTime.Equal(bars[3].Time) {
		t.Fatalf("last bar: %+v %v", r, err)
	}
	d.Long.Entry = true
	d.Long.Exit = true
	r, err = Evaluate(d, makeBars(2))
	if err != nil || r.State.Pending.Action != "exit" || r.State.Open == nil {
		t.Fatalf("pending exit: %+v %v", r, err)
	}
	d = simple()
	d.Series = []Series{{"a", "number", expr("rma", "close", float64(10))}, {"b", "boolean", true}}
	r, err = Evaluate(d, nil)
	if err != nil || r.Series["a"] != nil || r.Series["b"] != false || r.State.Status != "flat" {
		t.Fatalf("empty: %+v %v", r, err)
	}
	d.Long.Entry = true
	d.Risk = &Risk{ATR: "a", StopMultiplier: float64(1), RewardRisk: float64(1)}
	r, err = Evaluate(d, makeBars(2))
	if err != nil || r.Trades[0].Stop != nil {
		t.Fatalf("unseeded risk: %+v %v", r, err)
	}
	testRisk(&d)
	d.Risk.Enabled = false
	r, err = Evaluate(d, makeBars(2))
	if err != nil || r.Trades[0].Stop != nil {
		t.Fatal(r, err)
	}
	d.Series[0].Expr = float64(-1)
	if _, err = Evaluate(d, makeBars(2)); err == nil || !strings.Contains(err.Error(), "negative risk ATR") {
		t.Fatal(err)
	}
}
func TestInvalidBars(t *testing.T) {
	tests := []struct {
		name   string
		change func([]Bar)
	}{
		{"open", func(b []Bar) { b[0].Open = 0 }}, {"high", func(b []Bar) { b[0].High = 99 }}, {"low", func(b []Bar) { b[0].Low = 101 }}, {"close", func(b []Bar) { b[0].Close = math.NaN() }}, {"infinite", func(b []Bar) { b[0].High = math.Inf(1) }}, {"volume", func(b []Bar) { b[0].Volume = -1 }}, {"volume nan", func(b []Bar) { b[0].Volume = math.NaN() }}, {"volume inf", func(b []Bar) { b[0].Volume = math.Inf(1) }}, {"time", func(b []Bar) { b[0].Time = time.Time{} }}, {"duplicate", func(b []Bar) { b[1].Time = b[0].Time }}, {"unordered", func(b []Bar) { b[0].Time = b[1].Time.Add(time.Minute) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bars := makeBars(2)
			tt.change(bars)
			if _, err := Evaluate(simple(), bars); err == nil {
				t.Fatal("invalid bars accepted")
			}
		})
	}
}
func TestExpressionSemantics(t *testing.T) {
	d := simple()
	d.Params["n"] = float64(2)
	d.Params["flag"] = true
	tests := []struct {
		name, typ string
		x         Expr
		want      any
	}{
		{"add", "number", expr("+", float64(2), float64(3)), float64(5)},
		{"minus", "number", expr("-", float64(2), float64(3)), float64(-1)},
		{"times", "number", expr("*", float64(2), float64(3)), float64(6)},
		{"divide", "number", expr("/", float64(6), float64(3)), float64(2)},
		{"zero", "number", expr("/", float64(6), float64(0)), nil},
		{"overflow", "number", expr("*", float64(1e308), float64(1e308)), nil},
		{"ifTrue", "number", expr("if", "flag", float64(1), float64(2)), float64(1)},
		{"ifFalse", "number", expr("if", false, float64(1), float64(2)), float64(2)},
		{"not", "boolean", expr("not", false), true},
		{"and", "boolean", expr("and", true, false), false},
		{"or", "boolean", expr("or", true, false), true},
		{"equalBool", "boolean", expr("==", true, true), true},
		{"unequalBool", "boolean", expr("!=", true, false), true},
		{"equalNum", "boolean", expr("==", float64(2), "n"), true},
		{"unequalNum", "boolean", expr("!=", float64(2), float64(3)), true},
		{"ge", "boolean", expr(">=", float64(2), float64(2)), true},
		{"le", "boolean", expr("<=", float64(2), float64(2)), true},
		{"na", "boolean", expr("na", expr("prev", "close", float64(500))), true},
		{"prevParam", "number", expr("prev", "n", float64(1)), float64(2)},
		{"prevOpen", "number", expr("prev", "open", float64(1)), float64(100)},
		{"prevHigh", "number", expr("prev", "high", float64(1)), float64(101)},
		{"prevLow", "number", expr("prev", "low", float64(1)), float64(99)},
		{"prevVolume", "number", expr("prev", "volume", float64(1)), float64(1000)},
	}
	for _, op := range []string{">", ">=", "<", "<=", "==", "!="} {
		tests = append(tests, struct {
			name, typ string
			x         Expr
			want      any
		}{"missing" + fmtOperator(op), "boolean", expr(op, expr("prev", "close", float64(500)), float64(0)), false})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d.Series = []Series{{"result_" + tt.name, tt.typ, tt.x}}
			r, err := Evaluate(d, makeBars(2))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(r.Series["result_"+tt.name], tt.want) {
				t.Fatalf("%v want %v", r.Series["result_"+tt.name], tt.want)
			}
			if _, err = json.Marshal(r); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func fmtOperator(op string) string {
	return strings.NewReplacer(">", "gt", "<", "lt", "=", "eq", "!", "not").Replace(op)
}
func TestDescribeAndLibraryIsolation(t *testing.T) {
	d := CoreV2()
	d.Params["maLen"] = float64(7)
	if CoreV2().Params["maLen"] != float64(50) {
		t.Fatal("shared built-in state")
	}
	d = simple()
	d.Series = []Series{{"ma", "number", expr("ema", "close", float64(50))}}
	d.Long.Entry = expr(">", "close", "ma")
	rules := Describe(d)
	if len(rules) != 3 || rules[1].Expression != "(close > EMA(close, 50))" || rules[1].Direction != "long" {
		t.Fatal(rules)
	}
	rules = Describe(CoreV2())
	if len(rules) != len(CoreV2().Series)+6 || rules[len(rules)-1].Risk == nil || rules[len(rules)-1].Risk.StopMultiplier != 2 || rules[len(rules)-1].Risk.RewardRisk != 1.5 {
		t.Fatal(rules)
	}
	d.Version = 99
	if Describe(d) != nil {
		t.Fatal("invalid description")
	}
}

func TestLazyConditionsKeepPineCallHistory(t *testing.T) {
	d := simple()
	condition := expr(">", "close", "open")
	d.Series = []Series{
		{"global", "number", expr("sma", "close", float64(2))},
		{"branch", "number", expr("if", condition, expr("sma", "close", float64(2)), float64(-1))},
		{"conjunction", "boolean", expr("and", condition, expr(">", expr("sma", "close", float64(2)), float64(0)))},
		{"disjunction", "boolean", expr("or", expr("not", condition), expr(">", expr("sma", "close", float64(2)), float64(0)))},
	}
	bars := makeBars(4)
	for i, close := range []float64{99, 102, 99, 104} {
		bars[i].Close = close
		bars[i].High = math.Max(101, close)
	}
	first, err := Evaluate(d, bars[:2])
	if err != nil {
		t.Fatal(err)
	}
	if first.Series["branch"] != nil || first.Series["conjunction"] != false || first.Series["disjunction"] != false {
		t.Fatal(first.Series)
	}
	final, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	if final.Series["global"] != 101.5 || final.Series["branch"] != float64(103) || final.Series["conjunction"] != true || final.Series["disjunction"] != true {
		t.Fatal(final.Series)
	}
}

func TestPineComparisonPrecision(t *testing.T) {
	d := simple()
	for _, test := range []struct {
		op   string
		a, b float64
		want bool
	}{
		{"==", 1.0000000001, 1, true}, {"!=", 1.0000000001, 1, false},
		{">", 1.0000000001, 1, false}, {">=", 1.0000000001, 1, true},
		{"<", 1, 1.0000000001, false}, {"<=", 1, 1.0000000001, true},
		{">", 1.000000001, 1, true}, {"==", -1.0000000001, -1, true},
		{"==", 1e308, 1e308, true},
		{">", 2e300, 1e300, true},
		{"!=", 1e14, math.Nextafter(1e14, math.Inf(1)), true},
	} {
		d.Long.Entry = expr(test.op, test.a, test.b)
		r, err := Evaluate(d, makeBars(1))
		if err != nil {
			t.Fatal(err)
		}
		if (r.State.Pending != nil) != test.want {
			t.Fatalf("%g %s %g got %+v", test.a, test.op, test.b, r.State)
		}
	}
}

func repeatedRiskBars() []Bar {
	bars := makeBars(5)
	for i := 1; i < len(bars); i++ {
		bars[i].Close = 101
		bars[i].High = 102
	}
	return bars
}
func repeatedRiskDefinition() Definition {
	d := simple()
	d.Long.Entry = true
	d.Series = []Series{{"atrValue", "number", "close"}}
	d.Risk = &Risk{ATR: "atrValue", StopMultiplier: float64(.02), RewardRisk: float64(2)}
	return d
}
func TestSameDirectionKeepsATRByDefault(t *testing.T) {
	d := repeatedRiskDefinition()
	result, err := Evaluate(d, repeatedRiskBars())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Trades) != 1 || result.State.Open == nil || *result.State.Open.RiskATR != 100 || *result.State.Open.Stop != 98 || *result.State.Open.Target != 104 || result.State.Pending != nil || result.State.Open.Relocks != 0 {
		t.Fatal(result)
	}
}
func TestSameDirectionRelocksATRNextBar(t *testing.T) {
	d := repeatedRiskDefinition()
	d.Params["relock"] = true
	d.Risk.RelockOnSignal = "relock"
	bars := repeatedRiskBars()
	first, err := Evaluate(d, bars[:2])
	if err != nil {
		t.Fatal(err)
	}
	if *first.State.Open.RiskATR != 101 || first.State.Open.Relocks != 1 {
		t.Fatal("signal-bar close did not publish the next bracket", first)
	}
	result, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	trade := result.State.Open
	if len(result.Trades) != 1 || trade == nil || *trade.RiskATR != 101 || *trade.EntryATR != 100 || *trade.Stop != float64(100-float64(101*.02)) || *trade.Target != float64(100+float64(float64(101*.02)*2)) || trade.Relocks != 4 || *trade.FillPrice != 100 || !trade.FillTime.Equal(bars[1].Time) || !trade.SignalTime.Equal(bars[0].Time) {
		t.Fatal(result)
	}
	// The close of bar 1 widens the stop to 97.98 for bar 2. Today's 98
	// stop remains active through bar 1, which never reaches it.
	bars[2].Low = 97.99
	result, err = Evaluate(d, bars[:3])
	if err != nil || result.State.Open == nil {
		t.Fatal(result, err)
	}
}

func TestRiskOverflowFailsClosed(t *testing.T) {
	for _, direction := range []string{"long", "short"} {
		for _, scenario := range []string{"target product", "stop product", "fill addition"} {
			t.Run(direction+" "+scenario, func(t *testing.T) {
				d := simple()
				signalAtFirst(&d)
				testRisk(&d)
				if direction == "short" {
					d.Short = d.Long
					d.Long = nil
				}
				bars := makeBars(3)
				switch scenario {
				case "target product":
					d.Risk.RewardRisk = float64(1e308)
				case "stop product":
					d.Risk.StopMultiplier = float64(1e308)
				case "fill addition":
					d.Series[0].Expr = float64(1e308)
					d.Risk.RewardRisk = float64(.5)
					bars[1].Open = 1.5e308
					bars[1].Close = 1.5e308
					bars[1].High = 1.6e308
					bars[1].Low = 1.4e308
				}
				bars[2].Low = 97
				if validation := Validate(d); !validation.OK() {
					t.Fatal(validation.Error())
				}
				_, err := Evaluate(d, bars)
				if err == nil || !strings.Contains(err.Error(), "non-finite risk levels") {
					t.Fatalf("overflow must fail closed: %v", err)
				}
				expectedPhase := "signal"
				if scenario == "fill addition" {
					expectedPhase = "fill"
				}
				if !strings.Contains(err.Error(), expectedPhase+" bar") {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestStructuredRiskDescription(t *testing.T) {
	d := CoreV2()
	rules := Describe(d)
	for _, rule := range rules {
		if rule.Kind == "risk" {
			if rule.Expression != "" || rule.Risk == nil {
				t.Fatal(rule)
			}
			r := rule.Risk
			if r.ATR != "atrValue" || r.StopMultiplier != 2 || r.RewardRisk != 1.5 || !r.Enabled || !r.RelockOnSignal || r.Fill != "next_open" || r.BothInBar != "stop" {
				t.Fatal(r)
			}
		}
	}
	d.Risk.Enabled = false
	d.Risk.RelockOnSignal = nil
	rules = Describe(d)
	r := rules[len(rules)-1].Risk
	if r.Enabled || r.RelockOnSignal {
		t.Fatal(r)
	}
}

func TestUndefinedRelockPreservesExistingBracket(t *testing.T) {
	d := simple()
	d.Long.Entry = true
	testRisk(&d)
	d.Risk.RelockOnSignal = true
	d.Series[0].Expr = expr("if", expr(">", "close", float64(100)), expr("/", float64(0), float64(0)), float64(2))
	bars := makeBars(3)
	bars[1].Close = 101
	bars[2].Low = 97
	result, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Trades) != 1 || result.Trades[0].ExitReason != "stop" || *result.Trades[0].RiskATR != 2 || result.Trades[0].Relocks != 0 {
		t.Fatal(result)
	}
}

func TestIgnoredEntryDoesNotReadUnusedRisk(t *testing.T) {
	d := simple()
	d.Long.Entry = true
	testRisk(&d)
	d.Series[0].Expr = expr("if", expr(">", "close", float64(100)), float64(-1), float64(2))
	bars := makeBars(3)
	bars[1].Close = 101
	bars[2].Close = 101
	result, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	if *result.State.Open.RiskATR != 2 || result.State.Open.Relocks != 0 {
		t.Fatal(result)
	}
}

func relockPublicationFixture() (Definition, []Bar) {
	d := simple()
	d.Series = []Series{{"atrValue", "number", expr("-", "high", "low")}}
	d.Long.Entry = expr(">", "volume", float64(1500))
	d.Risk = &Risk{ATR: "atrValue", StopMultiplier: float64(1), RewardRisk: float64(2), RelockOnSignal: true}
	bars := makeBars(4)
	bars[0].Volume = 2000
	bars[2].High = 102
	bars[2].Low = 98.5
	bars[2].Volume = 2000
	bars[3].Low = 97.5
	return d, bars
}
func TestStatePublishesLatestRelock(t *testing.T) {
	d, bars := relockPublicationFixture()
	signal, err := Evaluate(d, bars[:3])
	if err != nil {
		t.Fatal(err)
	}
	trade := signal.State.Open
	if trade == nil || signal.State.Status != "open" || *trade.FillPrice != 100 || *trade.EntryATR != 2 || *trade.RiskATR != 3.5 || *trade.Stop != 96.5 || *trade.Target != 107 || trade.Relocks != 1 {
		t.Fatal(signal)
	}
	next, err := Evaluate(d, bars)
	if err != nil {
		t.Fatal(err)
	}
	if next.State.Open == nil || next.Trades[0].ExitTime != nil || *next.State.Open.Stop != 96.5 || *next.State.Open.Target != 107 {
		t.Fatal(next)
	}
	// Narrowing only affects the next bar, not the signal bar's already checked range.
	bars[2].Open = 99
	bars[2].Close = 99
	bars[2].Low = 98.5
	bars[2].High = 99.5
	narrowed, err := Evaluate(d, bars[:3])
	if err != nil {
		t.Fatal(err)
	}
	if narrowed.State.Open == nil || *narrowed.State.Open.Stop != 99 || narrowed.State.Open.ExitTime != nil {
		t.Fatal(narrowed)
	}
}
func TestDisabledRiskDoesNotRelock(t *testing.T) {
	for _, param := range []bool{false, true} {
		d, bars := relockPublicationFixture()
		d.Risk.Enabled = false
		if param {
			d.Params["riskOn"] = false
			d.Risk.Enabled = "riskOn"
		}
		result, err := Evaluate(d, bars)
		if err != nil {
			t.Fatal(err)
		}
		trade := result.State.Open
		if trade == nil || trade.Stop != nil || trade.Target != nil || trade.Relocks != 0 || *trade.RiskATR != 2 || *trade.EntryATR != 2 {
			t.Fatal(result)
		}
	}
}
func TestPublishedFieldContract(t *testing.T) {
	result, err := Evaluate(CoreV2(), makeBars(3))
	if err != nil {
		t.Fatal(err)
	}
	if result.Warmup != 16 || result.Stable != 216 {
		t.Fatal(result)
	}
	d, bars := relockPublicationFixture()
	result, err = Evaluate(d, bars[:3])
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	if _, ok := fields["stable"]; !ok {
		t.Fatal(string(raw))
	}
	var trades []map[string]json.RawMessage
	_ = json.Unmarshal(fields["trades"], &trades)
	if _, ok := trades[0]["risk_atr"]; !ok {
		t.Fatal(string(raw))
	}
	if _, ok := trades[0]["atr"]; ok {
		t.Fatal("ambiguous trade atr field remains")
	}
	pending, err := Evaluate(d, bars[:1])
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(pending.State.Pending)
	if strings.Contains(string(raw), "provisional") {
		t.Fatal(string(raw))
	}
}
func TestLargeComparisonOperandIsPreserved(t *testing.T) {
	for _, x := range []float64{math.Nextafter(1<<23, math.Inf(1)), math.Nextafter(-(1 << 23), math.Inf(-1)), 1e300, 2e300} {
		if got := pineComparisonNumber(x); got != x {
			t.Fatalf("operand changed: %.17g -> %.17g", x, got)
		}
	}
}
