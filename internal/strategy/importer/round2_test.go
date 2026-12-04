package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func assertSourceScan(t *testing.T, script string, accepted bool) {
	t.Helper()
	r := scanBackground(script)
	if (len(r.problems) == 0) != accepted {
		t.Fatalf("scan accepted=%v problems=%+v\n%s", accepted, r.problems, script)
	}
}
func assertC41Scans(t *testing.T) {
	t.Helper()
	for _, name := range []string{"Capital41_Core_Strategy_v2.pine", "Capital41_Fusion_Core_Strategy_v3.pine"} {
		raw, err := os.ReadFile("../../../third_party/capital41/" + name)
		if err != nil {
			t.Fatal(err)
		}
		assertSourceScan(t, string(raw), true)
	}
}

func TestScopedNamesRefuseBuiltinsAtUse(t *testing.T) {
	for _, tc := range []struct {
		name, body, construct string
		line                  int
	}{
		{"helper parameter", "f(hour) => hour*2\nok=hour>=10\nif ok\n    strategy.entry(\"L\",strategy.long)", "hour", 3},
		{"self initializer", "hour=hour\nif hour>0\n    strategy.entry(\"L\",strategy.long)", "hour", 2},
		{"typed self initializer", "int minute=minute\nif minute>0\n    strategy.entry(\"L\",strategy.long)", "minute", 2},
		{"block local", "if close>open\n    month=1\nok=month==12\nif ok\n    strategy.entry(\"L\",strategy.long)", "month", 4},
		{"visual local", "if barstate.islast\n    dayofweek=1\n    label.new(0,close,\"x\")\nok=dayofweek==1\nif ok\n    strategy.entry(\"L\",strategy.long)", "dayofweek", 5},
		{"for local", "for hour=0 to 1\n    label.new(hour,close,\"x\")\nok=hour>=10\nif ok\n    strategy.entry(\"L\",strategy.long)", "hour", 4},
		{"later declaration", "ok=hour>=10\nhour=1\nif ok\n    strategy.entry(\"L\",strategy.long)", "hour", 2},
		{"dotted declaration", "session.ismarket=true\nif session.ismarket\n    strategy.entry(\"L\",strategy.long)", "session.ismarket", 3},
		{"header assignment", "if close>open and hour=10\n    strategy.entry(\"L\",strategy.long)", "hour", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &fakeModel{}
			r, err := Import(context.Background(), m, "strategy(\"T\")\n"+tc.body)
			found := false
			for _, p := range r.Problems {
				if p.Construct == tc.construct && p.Line == tc.line {
					found = true
				}
			}
			if err != nil || !found || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
			assertC41Scans(t)
		})
	}
	for _, body := range []string{
		"f(hour) => hour*2\nx=f(close)\nif x>10\n    strategy.entry(\"L\",strategy.long)",
		"f(hour) =>\n    x=hour*2\n    x\nx=f(close)\nif x>10\n    strategy.entry(\"L\",strategy.long)",
		"if close>open\n    hour=1\n    if hour>0\n        strategy.entry(\"L\",strategy.long)",
		"hour=input.int(10)\nif close>hour\n    strategy.entry(\"L\",strategy.long)",
	} {
		assertSourceScan(t, "strategy(\"T\")\n"+body, true)
	}
}

func TestPositionAndRiskBoundariesBeforeModel(t *testing.T) {
	for _, tc := range []struct {
		name, body, construct string
		line                  int
	}{
		{"average price signal", "strategy.entry(\"L\",strategy.long)\nif strategy.position_size>0 and close<strategy.position_avg_price*0.9\n    strategy.close(\"L\")", "strategy.position_avg_price", 3},
		{"size arithmetic", "ok=strategy.position_size>2 or strategy.position_size*close>1000\nif ok\n    strategy.entry(\"L\",strategy.long)", "strategy.position_size", 2},
		{"percent stop", "strategy.entry(\"L\",strategy.long)\nstrategy.exit(\"X\",from_entry=\"L\",stop=strategy.position_avg_price*0.98)", "strategy.exit.stop", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &fakeModel{}
			r, err := Import(context.Background(), m, "strategy(\"T\")\n"+tc.body)
			found := false
			for _, p := range r.Problems {
				if p.Construct == tc.construct && p.Line == tc.line {
					found = true
				}
			}
			if err != nil || !found || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
			assertC41Scans(t)
		})
	}
	base := "strategy(\"T\")\natr=ta.atr(14)\nenter=close>open\nvar float entryAtr=na\nif enter\n    entryAtr := atr\n    strategy.entry(\"L\",strategy.long)\n"
	for _, header := range []string{"not na(entryAtr) and close>open", "not na(entryAtr) and strategy.position_size>2", "not na(entryAtr) or strategy.position_size>0"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, base+"if "+header+"\n    stopL=strategy.position_avg_price-entryAtr*2\n    strategy.exit(\"X\",\"L\",stop=stopL)")
		if err != nil || len(r.Problems) == 0 || m.calls != 0 {
			t.Fatal(r, err, m.calls)
		}
	}
	for _, side := range []string{"stop", "limit"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, base+"strategy.exit(\"X\",\"L\","+side+"=strategy.position_avg_price*0.98)")
		found := false
		for _, p := range r.Problems {
			if p.Construct == "strategy.exit."+side {
				found = true
			}
		}
		if err != nil || !found || m.calls != 0 {
			t.Fatal(r, err, m.calls)
		}
	}
	assertC41Scans(t)
}

const crossScript = `strategy("EMA Cross",initial_capital=10000,commission_type=strategy.commission.percent,commission_value=0.075)
fastLen=input.int(2,"Fast",minval=1)
slowLen=input.int(3,"Slow",minval=1)
fast=ta.ema(close,fastLen)
slow=ta.ema(close,slowLen)
if ta.crossover(fast,slow)
    strategy.entry("L",strategy.long)
if ta.crossunder(fast,slow)
    strategy.entry("S",strategy.short)
plot(fast)
plot(slow)`

func TestCrossExpansionFixture(t *testing.T) {
	m := &fakeModel{answers: []map[string]any{fixture(t, "ema-cross")}, check: func(system, _ string, _ map[string]any) {
		for _, term := range []string{"ta.crossover(a,b)", "prev(a,1) <= prev(b,1)", "ta.crossunder(a,b)", "prev(a,1) >= prev(b,1)", "math.abs(x)", "math.max(a,b)", "math.min(a,b)"} {
			if !strings.Contains(system, term) {
				t.Fatal(term)
			}
		}
	}}
	r, err := Import(context.Background(), m, crossScript)
	if err != nil || len(r.Problems) > 0 || m.calls != 1 || len(r.Rules) == 0 {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}

func TestFalseRefusalScripts(t *testing.T) {
	rsi := `strategy("RSI")
length=input.int(14,"RSI",minval=1,group="Signals")
oversold=input.int(30,"Oversold")
overbought=input.int(70,"Overbought")
mult=input.float(2,"ATR",step=0.1)
r=ta.rsi(close,length)
atr=ta.atr(length)
longEntry=r<oversold
var float entryAtr=na
if longEntry
    entryAtr := atr
    strategy.entry("L",strategy.long)
if not na(entryAtr)
    stopL=strategy.position_avg_price-entryAtr*mult
    targetL=strategy.position_avg_price+entryAtr*mult*2
    strategy.exit("X","L",stop=stopL,limit=targetL)
hline(oversold,"Oversold")
hline(overbought,"Overbought")`
	donchian := `strategy("Donchian")
upper=ta.highest(high,20)
lower=ta.lowest(low,20)
p1=plot(upper)
p2=plot(lower)
fill(p1,p2,color=color.new(color.blue,90))
if close>upper[1]
    strategy.entry("L",strategy.long)`
	donchianATR := strings.ReplaceAll(bracketBase, "enter=close>open", "upper=ta.highest(high,20)\nenter=close>upper[1]") + `stopDist=input.float(2)
rr=input.float(3)
if not na(entryAtr)
    distance=entryAtr*stopDist
    strategy.exit("X","L",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*rr)`
	expanded := strings.ReplaceAll(strings.ReplaceAll(crossScript, "ta.crossover(fast,slow)", "fast>slow and fast[1]<=slow[1]"), "ta.crossunder(fast,slow)", "fast<slow and fast[1]>=slow[1]") + "\nplotshape(close>open)"
	for _, tc := range []struct {
		name, script string
		accepted     bool
	}{
		{"core v2", readPine(t, "Capital41_Core_Strategy_v2.pine"), true},
		{"fusion v3", readPine(t, "Capital41_Fusion_Core_Strategy_v3.pine"), true},
		{"EMA crossover", crossScript, true},
		{"expanded EMA", expanded, true},
		{"RSI hlines", rsi, true},
		{"RSI inline lock", strings.ReplaceAll(rsi, "if longEntry", "if r < oversold"), true},
		{"Bollinger stdev", strings.ReplaceAll(donchian, "upper=ta.highest(high,20)", "upper=ta.stdev(close,20)"), false},
		{"Donchian handles", donchian, true},
		{"SMA close", simpleScript + "\nma=ta.sma(close,20)\nif close<ma\n    strategy.close(\"Long\",comment=\"Done\")\nbgcolor(color.red)", true},
		{"input source", simpleScript + "\nsrc=input.source(close)", false},
		{"math abs", simpleScript + "\nma=ta.sma(close,20)\ngap=math.abs(close-ma)\nif gap>1\n    strategy.close(\"Long\")", true},
		{"annotations", simpleScript + "\nplotshape(close>open,text=\"L\",textcolor=color.white)\nalertcondition(close>open)\nstrategy.close(\"Long\",alert_message=\"Exit\")", true},
		{"SMA volume filter", `strategy("Volume")
n=input.int(14)
ma=ta.sma(close,n)
if ta.crossover(close,ma) and volume>ta.sma(volume,n)
    strategy.entry("L",strategy.long)
if ta.crossunder(close,ma)
    strategy.close("L")`, true},
		{"RSI band", `strategy("Band")
lo=input.int(30)
hi=input.int(70)
r=ta.rsi(close,14)
if ta.crossover(r,lo)
    strategy.entry("L",strategy.long)
if ta.crossunder(r,hi)
    strategy.close("L")
hline(lo)
hline(hi)
plot(r)`, true},
		{"Donchian ATR bracket", donchianATR, true},
		{"EMA trend position exits", `strategy("Trend")
fast=ta.ema(close,9)
slow=ta.ema(close,21)
if fast>slow
    strategy.entry("L",strategy.long)
if fast<slow
    strategy.entry("S",strategy.short)
longExit=strategy.position_size>0 and close<fast
shortExit=strategy.position_size<0 and close>fast
if longExit
    strategy.close("L")
if shortExit
    strategy.close("S")`, true},
		{"native math range", `strategy("Range")
upper=math.max(high,high[1])
lower=math.min(low,low[1])
if close>upper[1]
    strategy.entry("L",strategy.long)
if close<lower[1]
    strategy.close("L")`, true},
		{"ternary filter inline EMAs", `strategy("Inline")
useVolume=input.bool(true)
filter=useVolume?volume>ta.sma(volume,20):true
if ta.crossover(ta.ema(close,9),ta.ema(close,21)) and filter
    strategy.entry("L",strategy.long)
if ta.crossunder(ta.ema(close,9),ta.ema(close,21))
    strategy.close("L")`, true},
		{"wrapped condition", "strategy(\"Wrapped\")\nif close>open and\n   volume>ta.sma(volume,20)\n    strategy.entry(\"L\",strategy.long)", true},
	} {
		t.Run(tc.name, func(t *testing.T) { assertSourceScan(t, tc.script, tc.accepted); assertC41Scans(t) })
	}
	for _, call := range []string{"hline(close)", "plotcandle(open,high,low,close)", "plotbar(open,high,low,close)", "handle=hline(30)\nfill(handle,handle)", "x=math.max(close,open)\ny=math.min(close,open)\nif x>y\n    strategy.close(\"Long\")", "if ta.cross(close,open)\n    strategy.close(\"Long\")"} {
		assertSourceScan(t, simpleScript+"\n"+call, true)
	}
}
func readPine(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../../../third_party/capital41/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRound2BoundsTitleControlsAndBuiltins(t *testing.T) {
	script := strings.Repeat("hour\n", (64*1024)/5)
	m := &fakeModel{}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) != 50 || r.Problems[0].Line != 1 || r.Problems[49].Line != 50 || m.calls != 0 {
		t.Fatal(len(r.Problems), err, m.calls)
	}
	// Later helper errors must not displace earlier source lines.
	r, err = Import(context.Background(), &fakeModel{}, strings.Repeat("hour\n", 60)+"f() =>\n    strategy.entry(\"L\",strategy.long)")
	if err != nil || len(r.Problems) != 50 || r.Problems[49].Line != 50 {
		t.Fatal(r, err)
	}
	for _, tc := range []struct{ header, name string }{
		{`strategy(shorttitle="S",title="Real")`, "Real"}, {`strategy("Position","Short")`, "Position"},
	} {
		m := &fakeModel{answers: []map[string]any{fixture(t, "minimal")}}
		r, err := Import(context.Background(), m, tc.header+"\nstrategy.entry(\"L\",strategy.long)")
		if err != nil || len(r.Problems) > 0 || r.Definition.Name != tc.name || m.calls != 1 {
			t.Fatal(r, err, m.calls)
		}
	}
	for _, script := range []string{"t=\"My\"\nstrategy(t)\nstrategy.entry(\"L\",strategy.long)", "strategy(\" \")\nstrategy.entry(\"L\",strategy.long)", "strategy()\nstrategy.entry(\"L\",strategy.long)"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, script)
		if err != nil || !hasProblem(r, "no_title") || m.calls != 0 {
			t.Fatal(r, err, m.calls)
		}
	}
	for _, c := range []rune{'\f', '\v', '\u001c', '\u0000', '\u007f'} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, simpleScript+"\nok=close>open\n// note"+string(c)+"ok=request.security(\"S\",\"D\",close)")
		if err != nil || !hasProblem(r, "syntax") || m.calls != 0 {
			t.Fatal(c, r, err, m.calls)
		}
	}
	for _, name := range []string{"nz", "na", "fixnan", "ema", "rsi", "crossover", "abs", "max", "min", "tostring", "stdev", "macd", "log", "hline", "plot", "float"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, "strategy(\"T\")\n"+name+"(x,y,z) => x\nif "+name+"(close)>0\n    strategy.entry(\"L\",strategy.long)")
		found := false
		for _, p := range r.Problems {
			if p.Construct == name && p.Line == 2 {
				found = true
			}
		}
		if err != nil || !found || m.calls != 0 {
			t.Fatal(name, r, err, m.calls)
		}
	}
	assertC41Scans(t)
}

func TestPositionalStringOptionsAndArityText(t *testing.T) {
	for _, named := range []bool{false, true} {
		for _, three := range []bool{false, true} {
			options := `["EMA","SMA"]`
			if three {
				options = `["EMA","SMA","RMA"]`
			}
			prefix := ""
			if named {
				prefix = "options="
			}
			script := simpleScript + "\nk=input.string(\"EMA\",\"MA\"," + prefix + options + ")"
			scanned := scanBackground(script)
			if (len(scanned.problems) == 0) == three {
				t.Fatal(named, three, scanned.problems)
			}
			if three && scanned.problems[0].Construct != "input.string.options" {
				t.Fatal(scanned.problems)
			}
		}
	}
	a := fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["series"] = []any{map[string]any{"name": "ma", "type": "number", "expr": []any{"ema", "close"}}}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, simpleScript+"\nma=ta.ema(close,10)")
	if err != nil || m.calls != 2 || !strings.Contains(fmt.Sprint(r.Problems), "运算参数数量错误") {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}

func TestModelProblemsAreCapped(t *testing.T) {
	a := fixture(t, "minimal")
	items := []any{}
	for i := 0; i < 60; i++ {
		items = append(items, map[string]any{"line": float64(61 - i), "reason": "unknown"})
	}
	a["unsupported"] = items
	r, err := Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, simpleScript+strings.Repeat("\n// unknown", 60))
	raw, _ := json.Marshal(r)
	if err != nil || len(r.Problems) != 50 || r.Problems[0].Line != 2 || r.Problems[49].Line != 51 || len(raw) > 20000 {
		t.Fatal(len(r.Problems), err)
	}
}

func TestScopeAndTaintDoNotSurviveShadowing(t *testing.T) {
	script := `strategy("T")
atr=ta.atr(14)
entry=close>open
var float locked=na
if entry
    locked := atr
    strategy.entry("L",strategy.long)
if not na(locked)
    distance=locked*2
    strategy.exit("X","L",stop=strategy.position_avg_price-distance)
distance=close
strategy.exit("Y","L",stop=strategy.position_avg_price-distance)`
	m := &fakeModel{}
	r, err := Import(context.Background(), m, script)
	found := false
	for _, p := range r.Problems {
		if p.Construct == "strategy.exit.stop" && p.Line == 12 {
			found = true
		}
	}
	if err != nil || !found || m.calls != 0 {
		t.Fatal(r, err, m.calls)
	}
	// A local parameter may shadow a helper, but it cannot become a callable.
	assertSourceScan(t, "strategy(\"T\")\nf(x)=>x\ng(f)=>f(close)\nstrategy.entry(\"L\",strategy.long)", false)
	// Large declaration lists must not create one full symbol-table copy per line.
	var large strings.Builder
	large.WriteString(simpleScript)
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&large, "\na%d=close", i)
	}
	assertSourceScan(t, large.String(), true)
}

func TestRiskGuardGrammarAndLocalBindings(t *testing.T) {
	base := `strategy("T")
useRisk=input.bool(true)
atr=ta.atr(14)
enter=close>open
var float lock=na
if enter
    lock := atr
    strategy.entry("L",strategy.long)
`
	for _, header := range []string{"useRisk and not na(lock)", "(useRisk and not (na(lock))) and strategy.position_size != 0", "true and not na(lock) and strategy.position_size>0.0"} {
		script := base + "if " + header + "\n    distance=lock*2\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*2)"
		assertSourceScan(t, script, true)
	}
	for _, header := range []string{"not na(lock) and (useRisk", "not na(lock) and ()", "not na(lock) and close==open", "not na(close)", "not na(lock) and strategy.position_size>=0", "not na(lock) and strategy.position_size>0*2"} {
		assertSourceScan(t, base+"if "+header+"\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-lock*2,limit=strategy.position_avg_price+lock*4)", false)
	}
	assertSourceScan(t, base+"if close>open\n    if not na(lock)\n        strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-lock*2,limit=strategy.position_avg_price+lock*4)", false)
	// Distance and anchor aliases may be declared outside the bracket block
	// when their reads feed only bracket arguments.
	assertSourceScan(t, base+"distance=lock*2\nstrategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*2)", true)
	assertSourceScan(t, base+"distance=strategy.position_avg_price-lock*2\nstrategy.exit(\"X\",\"L\",stop=distance,limit=strategy.position_avg_price+lock*4)", true)
	for _, input := range []string{"input.bool(true) and close>open", "input(true) or close<open"} {
		m := &fakeModel{}
		script := strings.ReplaceAll(base, "input.bool(true)", input) + "if useRisk and not na(lock)\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-lock*2,limit=strategy.position_avg_price+lock*4)"
		r, err := Import(context.Background(), m, script)
		if err != nil || len(r.Problems) == 0 || m.calls != 0 {
			t.Fatal(input, r, err, m.calls)
		}
	}
	assertC41Scans(t)
}

func TestNestedInputsKeepDistinctBindings(t *testing.T) {
	script := `strategy("T")
fast=ta.ema(close,length=input.int(3))
slow=ta.ema(close,length=input.int(10))
if ta.crossover(fast,slow)
    strategy.entry("L",strategy.long)
if ta.crossunder(fast,slow)
    strategy.entry("S",strategy.short)`
	scanned := scanBackground(script)
	if len(scanned.problems) > 0 || len(scanned.params) != 2 {
		t.Fatal(scanned.problems, scanned.params)
	}
	a := fixture(t, "ema-cross")
	d := a["definition"].(map[string]any)
	d["params"] = scanned.defaults
	fast, slow := "", ""
	for key, value := range scanned.defaults {
		if value == float64(3) {
			fast = key
		}
		if value == float64(10) {
			slow = key
		}
	}
	series := d["series"].([]any)
	series[0].(map[string]any)["expr"] = []any{"ema", "close", fast}
	series[1].(map[string]any)["expr"] = []any{"ema", "close", slow}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) > 0 || m.calls != 1 {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}

func TestNamedCallArgumentsDoNotDeclareSignalNames(t *testing.T) {
	assertSourceScan(t, strings.ReplaceAll(crossScript, "ta.crossover(fast,slow)", "ta.crossover(source1=fast,source2=slow)"), true)
	for _, header := range []string{"if (close>open and hour=10)", "if not (hour=10)", "if close>open and hour=10"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, "strategy(\"T\")\n"+header+"\n    strategy.entry(\"L\",strategy.long)")
		found := false
		for _, p := range r.Problems {
			if p.Construct == "hour" && p.Line == 2 {
				found = true
			}
		}
		if err != nil || !found || m.calls != 0 {
			t.Fatal(r, err, m.calls)
		}
	}
}

func TestAnonymousCrossingArgumentsHaveSourceBindings(t *testing.T) {
	script := "strategy(\"T\")\nif ta.crossover(ta.atr(14),ta.atr(28))\n    strategy.entry(\"L\",strategy.long)"
	scanned := scanBackground(script)
	if len(scanned.problems) > 0 || len(scanned.aliases) != 2 {
		t.Fatal(scanned.problems, scanned.aliases)
	}
	condition := scanned.statements[1]
	args := arguments(condition[3:callEnd(condition, 2)])
	first, second := scanned.aliases[expressionKey(args[0])], scanned.aliases[expressionKey(args[1])]
	a := fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["series"] = []any{map[string]any{"name": first, "type": "number", "expr": []any{"atr", float64(14)}}, map[string]any{"name": second, "type": "number", "expr": []any{"atr", float64(28)}}}
	d["long"] = map[string]any{"entry": []any{"and", []any{">", first, second}, []any{"<=", []any{"prev", first, float64(1)}, []any{"prev", second, float64(1)}}}, "exit": false}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) > 0 || m.calls != 1 {
		t.Fatal(r, err, m.calls)
	}
	// Source declarations reserve their normal names before temporaries are added.
	aliases := map[string]string{"existing": first}
	bindDerivedArguments(scanned.statements, aliases)
	if aliases[expressionKey(args[0])] == first {
		t.Fatal("temporary collided with a source binding", aliases)
	}
	bindDerivedArguments(scanned.statements, aliases)
	if len(aliases) != 3 {
		t.Fatal(aliases)
	}
	for _, expr := range []string{"ta.crossover(close+open,high+low)", "ta.cross(source1=close-open,source2=high-low)", "ta.crossunder(close,10)"} {
		s := scanBackground("strategy(\"T\")\nif " + expr + "\n    strategy.entry(\"L\",strategy.long)")
		if len(s.problems) > 0 || len(s.aliases) == 0 {
			t.Fatal(expr, s.problems, s.aliases)
		}
	}
	assertC41Scans(t)
}

func TestHelperDefaultsDoNotReadTheirOwnParameters(t *testing.T) {
	for _, signature := range []string{"f(hour=hour) => hour", "f(int minute=minute) => minute", "f(hour=hour+1) => hour"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, "strategy(\"T\")\n"+signature+"\nif f()>0\n    strategy.entry(\"L\",strategy.long)")
		found := false
		for _, p := range r.Problems {
			if (p.Construct == "hour" || p.Construct == "minute") && p.Line == 2 {
				found = true
			}
		}
		if err != nil || !found || m.calls != 0 {
			t.Fatal(signature, r, err, m.calls)
		}
	}
	assertSourceScan(t, "strategy(\"T\")\nf(hour=3) => hour\nif f(close)>0\n    strategy.entry(\"L\",strategy.long)", true)
	assertC41Scans(t)
}

func TestNumericInputOptions(t *testing.T) {
	for _, call := range []string{
		"input.int(14,options=[7,14,28])",
		"input.int(14,\"Length\",[7,14,28])",
		"input.float(1.5,options=[-1.0,1.5,2.0])",
		"input.float(1.5,\"Factor\",[-1.0,1.5,2.0])",
	} {
		script := simpleScript + "\nx=" + call
		scanned := scanBackground(script)
		if len(scanned.problems) != 0 {
			t.Fatal(call, scanned.problems)
		}
		a := fixture(t, "minimal")
		a["definition"].(map[string]any)["params"] = scanned.defaults
		m := &fakeModel{answers: []map[string]any{a}}
		r, err := Import(context.Background(), m, script)
		if err != nil || len(r.Problems) != 0 || m.calls != 1 {
			t.Fatal(call, r, err, m.calls)
		}
	}
	assertSourceScan(t, simpleScript+"\nx=input.int(14,options=[close,14])", false)
	assertSourceScan(t, simpleScript+"\nx=[7,14,28]", false)
	assertC41Scans(t)
}

func TestInvalidSeriesTypesNeverReachDiagnostics(t *testing.T) {
	for _, secret := range []string{"AnthropicPrivateType", "OpenAIPrivateType", "private-invalid-type"} {
		a := fixture(t, "minimal")
		a["definition"].(map[string]any)["series"] = []any{map[string]any{"name": "signal", "type": secret, "expr": true}}
		m := &fakeModel{answers: []map[string]any{a, a}, check: func(_, user string, _ map[string]any) {
			if strings.Contains(user, secret) {
				t.Fatal("model text reached repair", user)
			}
		}}
		r, err := Import(context.Background(), m, simpleScript+"\nsignal=true")
		raw, marshalErr := json.Marshal(r)
		if err != nil || marshalErr != nil || m.calls != 2 || !hasProblem(r, "validation") || strings.Contains(string(raw), secret) {
			t.Fatal(r, err, marshalErr, m.calls)
		}
	}
	assertC41Scans(t)
}

func TestAnonymousIndicatorHistoryBinding(t *testing.T) {
	script := "strategy(\"T\")\nif ta.atr(14)[1]>close\n    strategy.entry(\"L\",strategy.long)"
	scanned := scanBackground(script)
	name := scanned.aliases[expressionKey(scanned.statements[1][1:callEnd(scanned.statements[1], 2)+1])]
	if len(scanned.problems) != 0 || name == "" {
		t.Fatal(scanned.problems, scanned.aliases)
	}
	a := fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["series"] = []any{map[string]any{"name": name, "type": "number", "expr": []any{"atr", float64(14)}}}
	d["long"] = map[string]any{"entry": []any{">", []any{"prev", name, float64(1)}, "close"}, "exit": false}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) != 0 || m.calls != 1 {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}
