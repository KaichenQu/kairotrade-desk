package importer

import (
	"context"
	"strings"
	"testing"
)

func TestPreScanRules(t *testing.T) {
	for _, tc := range []struct{ name, script, construct string }{
		{"unknown call", "x=nz(close)", "nz"},
		{"trailing stop", `strategy.exit("L",trail_points=2)`, "strategy.exit.trail_points"},
		{"exit quantity", `strategy.exit("L",qty=2)`, "strategy.exit.qty"},
		{"close quantity", `strategy.close("L",qty_percent=50)`, "strategy.close.qty_percent"},
		{"close positional", `strategy.close("L",50)`, "strategy.close.positional_size"},
		{"exit positional", `strategy.exit("L","L",2)`, "strategy.exit.positional_size"},
		{"reassignment", "x := close", "mutable state"},
		{"modulo", "x=close%2", "%"},
		{"request", "x=request.security(syminfo.tickerid, \"D\", close)", "request.security"},
		{"request alternative", "x=request.financial(\"A\",\"B\",\"C\")", "request.financial"},
		{"timeframe", "x=timeframe.isintraday", "timeframe.isintraday"},
		{"quantity", "strategy.entry(\"L\", strategy.long, qty=2)", "strategy.entry.qty"},
		{"order quantity", "strategy.order(\"L\", strategy.long, qty=2)", "strategy.order.qty"},
		{"order", "strategy.order(\"L\", strategy.long)", "strategy.order"},
		{"positional quantity", "strategy.entry(\"L\", strategy.long, 2)", "strategy.entry.positional_size"},
		{"pyramiding", "strategy(\"X\",pyramiding=2)", "strategy.pyramiding"},
		{"sizing type", "strategy(\"X\",default_qty_type=strategy.percent_of_equity)", "strategy.default_qty_type"},
		{"sizing value", "strategy(\"X\",default_qty_value=2)", "strategy.default_qty_value"},
		{"risk", "strategy.risk.max_drawdown(5,strategy.percent_of_equity)", "strategy.risk.max_drawdown"},
		{"for", "for i = 0 to 2\n    x = close+i", "for"},
		{"while", "while close>open\n    x=1", "while"},
		{"array", "x=array.new_float(3)", "array.new_float"},
		{"matrix", "x=matrix.new<float>(2,2)", "matrix.new"},
		{"map", "x=map.new<string,float>()", "map.new"},
		{"array type", "array<float> x=na", "array"},
		{"matrix type", "matrix<float> x=na", "matrix"},
		{"map type", "map<string,float> x=na", "map"},
		{"array literal", "x=[1,2]", "array"},
		{"type", "type Point\n    float x", "type"},
		{"var", "var float x=0", "var"},
		{"varip", "varip float x=na", "varip"},
		{"unlocked state", "var float x=na\nx := close", "var"},
		{"indicator", "x=ta.macd(close,12,26,9)", "ta.macd"},
		{"history", "x=close[n]", "history offset"},
		{"math", "x=math.log(close)", "math.log"},
		{"string signal", "x=str.length(\"foo\")\nlong=x>2", "str.length"},
		{"session time", "x=time(\"D\")", "time"},
		{"clock time", "x=timenow", "timenow"},
		{"close time", "x=time_close", "time_close"},
		{"realtime", "x=barstate.isrealtime", "barstate.isrealtime"},
		{"symbol", "x=syminfo.mintick", "syminfo.mintick"},
		{"limit entry", "strategy.entry(\"L\",strategy.long,limit=close)", "strategy.entry.limit"},
		{"stop entry", "strategy.entry(\"L\",strategy.long,stop=close)", "strategy.entry.stop"},
		{"intrabar", "strategy(\"X\",calc_on_every_tick=true)", "strategy.calc_on_every_tick"},
		{"close fill", "strategy(\"X\",process_orders_on_close=true)", "strategy.process_orders_on_close"},
		{"fill recalc", "strategy(\"X\",calc_on_order_fills=true)", "strategy.calc_on_order_fills"},
		{"dynamic default", "x=input.int(close)", "input default"},
		{"missing default", "x=input.int()", "input default"},
		{"dynamic direction", "strategy.entry(\"L\",dir)", "strategy.entry.direction"},
		{"unknown strategy state", "x=strategy.closedtrades", "strategy.closedtrades"},
		{"method", "method x(float y)=>y", "method"},
		{"import", "import pkg/lib/1 as l", "import"},
		{"export", "export f(x)=>x", "export"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "// header\n" + tc.script
			m := &fakeModel{}
			r, err := Import(context.Background(), m, script)
			found := false
			for _, p := range r.Problems {
				if p.Kind == "unsupported" && p.Construct == tc.construct && p.Line == 2 {
					found = true
				}
			}
			if err != nil || !found || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
			for _, hidden := range []string{"// " + strings.ReplaceAll(tc.script, "\n", "\n// "), "label = " + quotePine(tc.script)} {
				r := scanBackground(simpleScript + "\n" + hidden)
				if len(r.problems) > 0 {
					t.Fatalf("comment/string hit: %q: %+v", hidden, r.problems)
				}
			}
		})
	}
}
func quotePine(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

func TestPreScanBoundaries(t *testing.T) {
	r := scanBackground("// line one\nx=request.security(\"S\",\"D\",close)\ny=request.security(\"S\",\"W\",close)")
	hits := 0
	for _, p := range r.problems {
		if p.Construct == "request.security" {
			hits++
			if p.Line != hits+1 {
				t.Fatal(p)
			}
		}
	}
	if hits != 2 {
		t.Fatal(r)
	}
	for _, s := range []string{"x=\"unterminated", "x='unterminated", "/* unfinished", "x=(close", "x=close)", "x='a\nb'"} {
		r := scanBackground(s)
		if len(r.problems) == 0 || r.problems[0].Kind != "invalid" {
			t.Fatal(s, r)
		}
	}
	for _, s := range []string{
		"plot(ta.macd(close,12,26,9))", "alertcondition(request.security(\"S\",\"D\",close))",
		"var table status=table.new(position.bottom_left,1,1)\nfor i = 0 to 3\n    table.cell(status,i,0,\"\")",
		"x=input.string(\"EMA\",options=[\"EMA\",\"SMA\"])",
		"x=input(1e2)\ny=input(true)\nz=input(\"x\")", "x=close[1]",
		"strategy(\"X\",pyramiding=0,calc_on_every_tick=false,calc_on_order_fills=false,process_orders_on_close=false)",
		"x='escaped \\' string'\ny=\"escaped \\\" string\"",
		"strategy.entry(direction=strategy.long,id=\"L\")\nstrategy.entry(direction=strategy.short,id=\"S\")",
	} {
		r := scanBackground(simpleScript + "\n" + s)
		if len(r.problems) > 0 {
			t.Fatal(s, r.problems)
		}
	}
	for _, s := range []string{
		"var float locked=na", "var float locked=na\nlocked := atr", "var int locked=na\nlocked := atr",
		"atr=ta.atr(14)\nvar float locked=na\nif signal\n    locked := atr\n    strategy.entry(\"L\",strategy.long)\nlocked := close",
		"atr=ta.atr(14)\nvar float locked=na\nif signal\n    locked := atr\n    x=1",
		"atr=ta.atr(14)\nvar float locked=na\nif signal\n    locked := atr\n    strategy.entry(\"L\",strategy.long)\n    x=1",
		"x=input.string(\"x\",options=[close])",
	} {
		r := scanBackground(s)
		if len(r.problems) == 0 {
			t.Fatal(s, r)
		}
	}
}

func TestATRStateCannotAffectSignals(t *testing.T) {
	base := "atr=ta.atr(14)\nvar float locked=na\nif signal\n    locked := atr\n    strategy.entry(\"L\",strategy.long)\n"
	for _, tail := range []string{
		"long=locked>close", "distance=locked*2\nif distance>close\n    strategy.entry(\"L\",strategy.long)",
		"distance=ta.sma(locked,14)", "distance=locked[1]", "strategy.close(\"L\",comment=locked)",
	} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, base+tail)
		found := false
		for _, p := range r.Problems {
			if p.Construct == "var" {
				found = true
			}
		}
		if err != nil || !found || m.calls != 0 {
			t.Fatal(tail, r, err, m.calls)
		}
	}
}

func TestReusedInputNamesRefuseBeforeModel(t *testing.T) {
	m := &fakeModel{}
	r, err := Import(context.Background(), m, "a=input.int(3)\na=input.int(10)")
	if err != nil || len(r.Problems) != 1 || r.Problems[0].Construct != "input name reused" || r.Problems[0].Line != 2 || m.calls != 0 {
		t.Fatal(r, err, m.calls)
	}
}
