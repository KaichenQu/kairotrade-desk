package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func refuseAt(t *testing.T, script, construct string, line int) {
	t.Helper()
	m := &fakeModel{}
	r, err := Import(context.Background(), m, script)
	found := false
	for _, p := range r.Problems {
		found = found || p.Construct == construct && p.Line == line
	}
	if err != nil || !found || m.calls != 0 {
		t.Fatal(construct, line, r, err, m.calls)
	}
	assertC41Scans(t)
}

func TestPositionStateCannotGateEntries(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		line         int
	}{
		{"flat two-sided", "strategy(\"T\")\nlongC=close>open\nshortC=close<open\nif longC and strategy.position_size==0\n    strategy.entry(\"L\",strategy.long)\nif shortC and strategy.position_size==0\n    strategy.entry(\"S\",strategy.short)", 4},
		{"short to long", "strategy(\"T\")\nif close>open and strategy.position_size<0\n    strategy.entry(\"L\",strategy.long)", 2},
		{"ternary", "strategy(\"T\")\nlvl=strategy.position_size>0?low:high\nok=close>lvl\nif ok\n    strategy.entry(\"L\",strategy.long)", 2},
		{"intermediate", "strategy(\"T\")\nflat=strategy.position_size==0\ngate=flat and close>open\nif gate\n    strategy.entry(\"L\",strategy.long)", 2},
		{"long only flat", "strategy(\"T\")\nif strategy.position_size==0\n    strategy.entry(\"L\",strategy.long)", 2},
		{"else entry", "strategy(\"T\")\nif strategy.position_size>0\n    strategy.close(\"L\")\nelse\n    strategy.entry(\"L\",strategy.long)", 2},
	} {
		t.Run(tc.name, func(t *testing.T) { refuseAt(t, tc.script, "strategy.position_size", tc.line) })
	}
	for _, code := range []string{
		"if strategy.position_size>0 and close<open\n    strategy.close(\"Long\")",
		"exitGate=strategy.position_size>0 and close<open\nif exitGate\n    strategy.close(\"Long\")\nalertcondition(exitGate)",
		"hasLong=strategy.position_size>0\nexitLong=hasLong and close<open\nif exitLong\n    strategy.close(\"Long\")",
		"hasLong=strategy.position_size>0\nfirst=hasLong and close<open\nsecond=first and volume>0\nif second\n    strategy.close(\"Long\")",
	} {
		assertSourceScan(t, simpleScript+"\n"+code, true)
	}
}

const bracketBase = `strategy("T")
atr=ta.atr(14)
enter=close>open
var float entryAtr=na
if enter
    entryAtr := atr
    strategy.entry("L",strategy.long)
`

func TestBracketShapesBeforeModel(t *testing.T) {
	for _, tc := range []struct{ name, code, leg string }{
		{"swing capped", "swing=ta.lowest(low,10)\nif not na(entryAtr)\n    stopA=strategy.position_avg_price-entryAtr*2\n    strategy.exit(\"X\",\"L\",stop=math.max(stopA,swing),limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"low anchor", "stopL=low-entryAtr*2\nstrategy.exit(\"X\",\"L\",stop=stopL,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"price offset", "swing=ta.lowest(low,10)\nif not na(entryAtr)\n    stopA=strategy.position_avg_price-entryAtr*2+swing*0.01\n    strategy.exit(\"X\",\"L\",stop=stopA,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"ternary", "if not na(entryAtr)\n    strategy.exit(\"X\",\"L\",stop=close>open?strategy.position_avg_price-entryAtr*2:low,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"dummy ATR", "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price*0.98-entryAtr*0,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"long wrong sign", "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price+entryAtr*2,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"limit wrong sign", "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*2,limit=strategy.position_avg_price-entryAtr*3)", "limit"},
		{"only stop", "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*2)", "limit"},
		{"only target", "strategy.exit(\"X\",\"L\",limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"ATR squared", "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*entryAtr,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
		{"zero distance", "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*0,limit=strategy.position_avg_price+entryAtr*3)", "stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := bracketBase + tc.code
			refuseAt(t, script, "strategy.exit."+tc.leg, strings.Count(script[:strings.LastIndex(script, "strategy.exit")], "\n")+1)
			if tc.name == "swing capped" || tc.name == "low anchor" || tc.name == "price offset" || tc.name == "ternary" || tc.name == "dummy ATR" {
				original := strings.ReplaceAll(script, ",limit=strategy.position_avg_price+entryAtr*3", "")
				refuseAt(t, original, "strategy.exit.stop", strings.Count(original[:strings.LastIndex(original, "strategy.exit")], "\n")+1)
			}
		})
	}
	for _, side := range []string{"long", "short"} {
		base := strings.ReplaceAll(bracketBase, "strategy.long", "strategy."+side)
		minus, plus := "-", "+"
		if side == "short" {
			minus, plus = plus, minus
		}
		script := base + "k=input.float(2)\nrr=input.float(3)\nif not na(entryAtr)\n    distance=entryAtr*k\n    target=distance*rr\n    stopL=strategy.position_avg_price" + minus + "distance\n    targetL=strategy.position_avg_price" + plus + "target\n    strategy.exit(id=\"X\",from_entry=\"L\",stop=stopL,limit=targetL)"
		assertSourceScan(t, script, true)
	}
	assertC41Scans(t)
}

func TestHelperBindingsDoNotExposeBareBuiltins(t *testing.T) {
	for _, declaration := range []string{"bar_index()=>0", "last_bar_index()=>0", "hour()=>1", "dayofweek(x)=>x"} {
		name := declaration[:strings.Index(declaration, "(")]
		refuseAt(t, "strategy(\"T\")\n"+declaration+"\nok="+name+">100\nif ok\n    strategy.entry(\"L\",strategy.long)", name, 3)
	}
}

func TestRepeatedLockDeclarationsAreBounded(t *testing.T) {
	script := "strategy(\"T\")\n" + strings.Repeat("var float e = na\n", 3800) + "strategy.entry(\"L\",strategy.long)"
	for _, source := range []string{script, simpleScript + strings.Repeat("\ngate=strategy.position_size>0", 2000)} {
		r := scanWithinWork(t, source)
		if len(source) > 64*1024 || len(r.problems) == 0 {
			t.Fatal(len(source), r.problems)
		}
	}
	assertC41Scans(t)
}

func TestDerivedBindingsUseExpressionSpans(t *testing.T) {
	for _, script := range []string{
		"strategy(\"T\")\nok=math.abs(math.max(close,open)*2)>1\nif ok\n    strategy.entry(\"L\",strategy.long)",
		"strategy(\"T\")\nx=close\nif ta.crossover(ta.ema(close,9)[1],x)\n    strategy.entry(\"L\",strategy.long)",
	} {
		r := scanBackground(script)
		seen := map[string]string{}
		for source, target := range r.aliases {
			if !strings.HasPrefix(source, "expression@") {
				continue
			}
			if previous, exists := seen[target]; exists && previous != source {
				t.Fatal(previous, source, target)
			}
			seen[target] = source
		}
		if len(r.problems) > 0 || len(seen) < 2 {
			t.Fatal(r.problems, r.aliases)
		}
	}
	assertC41Scans(t)
}

func TestDerivedCallBoundAndPromptBindings(t *testing.T) {
	script := simpleScript + strings.Repeat("\nm=math.max(math.abs(close-open),math.min(high-low,1))", 1100)
	m := &fakeModel{}
	r, err := Import(context.Background(), m, script)
	if err != nil || !hasProblem(r, "too_many_derived_calls") || m.calls != 0 {
		t.Fatal(len(script), r, err, m.calls)
	}
	for _, count := range []int{256, 257} {
		r := scanBackground(simpleScript + strings.Repeat("\nx=math.abs(close)", count))
		if (len(r.problems) == 0) != (count == 256) {
			t.Fatal(count, r.problems)
		}
	}
	a := fixture(t, "minimal")
	a["definition"].(map[string]any)["params"] = map[string]any{"ordinary": float64(3)}
	m = &fakeModel{answers: []map[string]any{a}, check: func(_, user string, _ map[string]any) {
		maps := 0
		for _, line := range strings.Split(user, "\n") {
			if !strings.HasPrefix(line, "{") {
				continue
			}
			aliases := map[string]string{}
			if err := json.Unmarshal([]byte(line), &aliases); err != nil {
				t.Fatal(err)
			}
			maps++
			for source, target := range aliases {
				if source == target {
					t.Fatal(source, target)
				}
			}
		}
		if maps != 2 {
			t.Fatal(maps, user)
		}
	}}
	_, err = Import(context.Background(), m, simpleScript+"\nordinary=input.int(3)")
	if err != nil || m.calls != 1 {
		t.Fatal(err, m.calls)
	}
	assertC41Scans(t)
}

func TestUnboundExpressionHistoryRefusesBeforeModel(t *testing.T) {
	for _, expression := range []string{"(ta.ema(close,9)-close)[1]", "(close-open)[1]", "helper(close)[1]"} {
		script := "strategy(\"T\")\nhelper(x)=>x\nok=" + expression + ">0\nif ok\n    strategy.entry(\"L\",strategy.long)"
		refuseAt(t, script, "history offset", 3)
	}
}

func TestNativeMathImport(t *testing.T) {
	for _, call := range []string{"math.abs(close-open)", "math.max(close,open)", "math.min(close,open)"} {
		a := fixture(t, "minimal")
		op := strings.TrimPrefix(call[:strings.Index(call, "(")], "math.")
		expression := []any{op, "close", "open"}
		if op == "abs" {
			expression = []any{op, []any{"-", "close", "open"}}
		}
		a["definition"].(map[string]any)["series"] = []any{map[string]any{"name": "result", "type": "number", "expr": expression}}
		m := &fakeModel{answers: []map[string]any{a}, check: func(system, _ string, _ map[string]any) {
			if strings.Contains(system, "1e300") || strings.Contains(system, "1e-300") {
				t.Fatal(system)
			}
		}}
		r, err := Import(context.Background(), m, simpleScript+"\nresult="+call)
		if err != nil || len(r.Problems) != 0 || m.calls != 1 {
			t.Fatal(fmt.Sprint(r), err, m.calls)
		}
	}
	assertC41Scans(t)
}

func TestMismatchedDelimitersRefuseBeforeBindings(t *testing.T) {
	for _, code := range []string{"math.abs(close]", "x=math.abs(close]", "math.max(close,open]", "math.min(close,open]", "([)]", "strategy(\"T\"]"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, simpleScript+"\n"+code)
		if err != nil || !hasProblem(r, "syntax") || m.calls != 0 {
			t.Fatal(code, r, err, m.calls)
		}
	}
	assertC41Scans(t)
}

func TestStaticRiskMultipliersAndAliases(t *testing.T) {
	for _, constants := range []string{"mult=2", "mult=2+1", "mult=4-1", "mult=(2+1)*2", "mult=2+3-1", "base=2\nmult=base", "base=2\nmult=(base*3)", "base=input.float(2)\nmult=base"} {
		script := bracketBase + constants + "\nif not na(entryAtr)\n    distance=entryAtr*mult\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*2)"
		assertSourceScan(t, script, true)
	}
	assertSourceScan(t, bracketBase+"if not na(entryAtr)\n    mult=2\n    factor=mult\n    distance=entryAtr*factor\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*2)", true)
	for _, value := range []string{"close", "ta.lowest(low,10)"} {
		script := bracketBase + "mult=" + value + "\nstrategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*mult,limit=strategy.position_avg_price+entryAtr*4)"
		refuseAt(t, script, "strategy.exit.stop", 9)
	}
	assertC41Scans(t)
}

func TestConstantRiskDivision(t *testing.T) {
	for _, code := range []string{
		"strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr/2,limit=strategy.position_avg_price+entryAtr*3)",
		"divisor=2\nother=divisor\nif not na(entryAtr)\n    distance=entryAtr/other\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*6)",
	} {
		assertSourceScan(t, bracketBase+code, true)
	}
	for _, divisor := range []string{"entryAtr", "0", "parameter"} {
		script := bracketBase + "parameter=input.float(2)\nstrategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr/" + divisor + ",limit=strategy.position_avg_price+entryAtr*3)"
		refuseAt(t, script, "strategy.exit.stop", 9)
	}
	refuseAt(t, "strategy(\"T\")\nhasLong=strategy.position_size>0\nlevel=hasLong?low:high\nif close<level\n    strategy.close(\"L\")\nstrategy.entry(\"L\",strategy.long)", "strategy.position_size", 2)
}

func TestStateUseInHelperDefaultsUsesEnclosingScope(t *testing.T) {
	script := "strategy(\"T\")\nhasLong=strategy.position_size>0\nf(hasLong=hasLong)=>hasLong\nif hasLong and close<open\n    strategy.close(\"L\")\nif f()\n    strategy.entry(\"L\",strategy.long)"
	refuseAt(t, script, "strategy.position_size", 2)
	script = bracketBase + "if not na(entryAtr)\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*2,limit=strategy.position_avg_price+entryAtr*4)\nf(entryAtr=entryAtr)=>entryAtr\nif f()>0\n    strategy.entry(\"L\",strategy.long)"
	m := &fakeModel{}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) == 0 || m.calls != 0 {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}

func TestSignedRiskCoefficientsNormalizeBeforeSideChecks(t *testing.T) {
	for _, side := range []string{"long", "short"} {
		base := strings.ReplaceAll(bracketBase, "strategy.long", "strategy."+side)
		stop, target := "+", "-"
		if side == "short" {
			stop, target = target, stop
		}
		for _, code := range []string{
			"strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price" + stop + "entryAtr*(-2),limit=strategy.position_avg_price" + target + "entryAtr*(-4))",
			"negative=-2\nif not na(entryAtr)\n    distance=entryAtr*negative\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price" + stop + "distance,limit=strategy.position_avg_price" + target + "distance*2)",
		} {
			assertSourceScan(t, base+code, true)
		}
	}
	refuseAt(t, bracketBase+"strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*(-2),limit=strategy.position_avg_price+entryAtr*4)", "strategy.exit.stop", 8)
	assertC41Scans(t)
}

func TestDrawingMathDoesNotConsumeSignalBudget(t *testing.T) {
	plot := "plot(" + strings.TrimSuffix(strings.Repeat("math.abs(close)+", 257), "+") + ")"
	for _, drawing := range []string{plot, "handle=" + plot + "\nfill(handle,handle)", "if barstate.islast\n    " + plot} {
		script := simpleScript + "\n" + drawing
		scanned := scanBackground(script)
		if len(scanned.problems) != 0 {
			t.Fatal(scanned.problems)
		}
		for key := range scanned.aliases {
			if strings.HasPrefix(key, "expression@") {
				t.Fatal(key, scanned.aliases)
			}
		}
		m := &fakeModel{answers: []map[string]any{fixture(t, "minimal")}}
		r, err := Import(context.Background(), m, script)
		if err != nil || len(r.Problems) != 0 || m.calls != 1 {
			t.Fatal(r, err, m.calls)
		}
	}
	assertC41Scans(t)
}

func TestBracketRewardRatioMustRemainRepresentable(t *testing.T) {
	for _, pair := range [][2]string{{"1e-308", "1e308"}, {"1e308", "1e-308"}} {
		script := bracketBase + "strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-entryAtr*" + pair[0] + ",limit=strategy.position_avg_price+entryAtr*" + pair[1] + ")"
		refuseAt(t, script, "strategy.exit.limit", 8)
	}
}

func TestM14TitleBoundsBeforeModel(t *testing.T) {
	for _, title := range []string{strings.Repeat("中", 201), strings.Repeat("x", 5000), "bad\x00title", "bad\ttitle", "bad\ntitle", "bad\rtitle", "bad\u0085title", "bad\x7ftitle", "bad\\ntitle"} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, "strategy(\""+title+"\")\nstrategy.entry(\"L\",strategy.long)")
		if err != nil || !hasProblem(r, "title_too_long") || m.calls != 0 || len(r.Problems) != 1 || r.Problems[0].Kind != "invalid" {
			t.Fatal(title, r, err, m.calls)
		}
		if r.Problems[0].ZH != "策略标题最多为 200 个 Unicode 字符，且不能包含控制字符。" || r.Problems[0].EN != "The strategy title must contain at most 200 Unicode characters and no control characters." {
			t.Fatal(r.Problems)
		}
	}
	title := strings.Repeat("中", 200)
	script := "strategy(\"" + title + "\")\nstrategy.entry(\"L\",strategy.long)"
	assertSourceScan(t, script, true)
	m := &fakeModel{answers: []map[string]any{fixture(t, "minimal")}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) != 0 || m.calls != 1 || r.Definition.Name != title {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}

func TestAssignedDrawingsDoNotChangeExitAliasUses(t *testing.T) {
	for _, plot := range []string{"plot(hasLong?1:0)", "p=plot(hasLong?1:0)", "p=plot(hasLong?1:0)\nfill(p,p)"} {
		script := simpleScript + "\nhasLong=strategy.position_size>0\nif hasLong and close<open\n    strategy.close(\"Long\")\n" + plot
		assertSourceScan(t, script, true)
	}
	assertSourceScan(t, bracketBase+"if not na(entryAtr)\n    distance=entryAtr*2\n    p=plot(distance)\n    strategy.exit(\"X\",\"L\",stop=strategy.position_avg_price-distance,limit=strategy.position_avg_price+distance*2)", true)
	assertC41Scans(t)
}
