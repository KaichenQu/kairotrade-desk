package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"kairotrade/internal/strategy"
)

func TestSourceIdentityAndSeriesNames(t *testing.T) {
	for _, badSeries := range []bool{false, true} {
		a := fixture(t, "minimal")
		d := a["definition"].(map[string]any)
		d["name"] = "Translated by Claude (Anthropic)"
		d["source"] = map[string]any{"url": "https://anthropic.com/claude", "author": "Anthropic claude-opus", "commit": "claude_commit", "path": "claude_path", "license": "claude_license"}
		name := "signal_1"
		if badSeries {
			name = "claude_opus_says_buy"
		}
		d["series"] = []any{map[string]any{"name": name, "type": "boolean", "expr": true}}
		d["long"] = map[string]any{"entry": name, "exit": false}
		m := &fakeModel{answers: []map[string]any{a}, check: func(_, _ string, s map[string]any) {
			properties := s["properties"].(map[string]any)["definition"].(map[string]any)["anyOf"].([]any)[0].(map[string]any)["properties"].(map[string]any)
			if properties["name"] != nil || properties["source"] != nil {
				t.Fatal("model identity remains in schema")
			}
		}}
		r, err := Import(context.Background(), m, simpleScript+"\nsignal=close>open")
		encoded, _ := json.Marshal(r)
		for _, text := range []string{"Claude", "Anthropic", "anthropic.com", "claude"} {
			if strings.Contains(string(encoded), text) {
				t.Fatal(string(encoded))
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if badSeries {
			if !hasProblem(r, "series_name") || m.calls != 2 {
				t.Fatal(r, m.calls)
			}
		} else if len(r.Problems) > 0 || r.Definition.Name != "Fixture" || r.Definition.Source != (strategy.Source{}) || m.calls != 1 {
			t.Fatal(r, m.calls)
		}
	}
	// A refused name is repairable without returning any of its text.
	bad := fixture(t, "minimal")
	bad["definition"].(map[string]any)["series"] = []any{map[string]any{"name": "vendor_private_name", "type": "number", "expr": 1}}
	m := &fakeModel{answers: []map[string]any{bad, fixture(t, "minimal")}}
	r, err := Import(context.Background(), m, "strategy('Escaped \\' title')\nstrategy.entry('L',strategy.long)")
	if err != nil || len(r.Problems) > 0 || r.Definition.Name != "Escaped ' title" || m.calls != 2 {
		t.Fatal(r, err, m.calls)
	}
}

func TestBareBuiltinsRefuseBeforeModel(t *testing.T) {
	for _, name := range []string{"hour", "minute", "dayofweek", "dayofmonth", "month", "year", "weekofyear", "bar_index", "last_bar_index", "session.ismarket", "time_tradingday", "chart.bg_color", "dividends.gross", "earnings.actual"} {
		t.Run(name, func(t *testing.T) {
			m := &fakeModel{}
			r, err := Import(context.Background(), m, "strategy(\"T\")\nok="+name+">0\nif ok\n    strategy.entry(\"L\",strategy.long)")
			found := false
			for _, p := range r.Problems {
				if p.Construct == name && p.Line == 2 {
					found = true
				}
			}
			if err != nil || !found || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
			for _, hidden := range []string{"// " + name, "text=" + quotePine(name)} {
				if s := scanBackground(simpleScript + "\n" + hidden); len(s.problems) > 0 {
					t.Fatal(s.problems)
				}
			}
		})
	}
}

func TestReviewPreScanCases(t *testing.T) {
	tests := []struct {
		name, script, construct, code string
		line                          int
	}{
		{"positional config", "strategy(\"T\",\"T\",true,format.price,2,scale.right,5,true,true)\nstrategy.entry(\"L\",strategy.long)", "strategy.positional_argument", "", 1},
		{"switch arm", "y=switch\n    fixnan(close)>0 => 1\n    => 0\nz=fixnan(ta.ema(close,10))\nstrategy.entry(\"L\",strategy.long)", "fixnan", "", 4},
		{"locked entry gate", "atr=ta.atr(14)\nlongEntry=close>open\nvar float entryAtr=na\nif longEntry\n    entryAtr := atr\n    strategy.entry(\"L\",strategy.long)\nif na(entryAtr)\n    strategy.entry(\"S\",strategy.short)", "var", "", 3},
		{"block comment", "/* x */", "", "syntax", 0},
		{"order helper", "go() =>\n    strategy.entry(\"L\",strategy.long)\n    1\nif barstate.islast\n    x=go()\n    label.new(0,close,\"x\")", "strategy.entry", "", 2},
		{"options", "k=input.string(\"EMA\",options=[\"EMA\",\"SMA\",\"RMA\"])\nstrategy.entry(\"L\",strategy.long)", "input.string.options", "", 1},
		{"no entry", "strategy(\"T\")", "", "no_entry", 0},
	}
	for _, op := range []string{"+=", "-=", "*=", "/=", "%="} {
		tests = append(tests, struct {
			name, script, construct, code string
			line                          int
		}{"mutation " + op, "x=0.0\nx " + op + " x[1]+1\nstrategy.entry(\"L\",strategy.long)", "mutable state", "", 2})
	}
	for _, sep := range []string{"\r", "\u0085", "\u2028", "\u2029"} {
		tests = append(tests, struct {
			name, script, construct, code string
			line                          int
		}{"separator " + fmt.Sprintf("%U", []rune(sep)[0]), "strategy(\"T\")\n// note" + sep + "filter=request.security(\"S\",\"D\",close)>0\nif filter\n    strategy.entry(\"L\",strategy.long)", "", "syntax", 0})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := &fakeModel{}
			r, err := Import(context.Background(), m, tc.script)
			found := false
			for _, p := range r.Problems {
				if tc.code != "" && p.Code == tc.code || tc.construct != "" && p.Construct == tc.construct && p.Line == tc.line {
					found = true
				}
			}
			if err != nil || !found || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
		})
	}
	m := &fakeModel{answers: []map[string]any{fixture(t, "minimal")}}
	r, err := Import(context.Background(), m, strings.ReplaceAll(simpleScript, "\n", "\r\n"))
	if err != nil || len(r.Problems) > 0 || m.calls != 1 {
		t.Fatal(r, err, m.calls)
	}
}

func TestRiskAndExactParams(t *testing.T) {
	raw, err := os.ReadFile("../../../third_party/capital41/Capital41_Core_Strategy_v2.pine")
	if err != nil {
		t.Fatal(err)
	}
	a := fixture(t, "core-v2")
	delete(a["definition"].(map[string]any), "risk")
	r, err := Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, string(raw))
	if err != nil || len(r.Problems) != 0 || r.Definition.Risk == nil {
		t.Fatal(r, err)
	}
	a = fixture(t, "minimal")
	a["definition"].(map[string]any)["risk"] = map[string]any{"atr": "x", "stop_multiplier": 1, "reward_risk": 1}
	a["definition"].(map[string]any)["series"] = []any{map[string]any{"name": "x", "type": "number", "expr": 1}}
	r, err = Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, simpleScript+"\nx=1")
	if err != nil || len(r.Problems) != 0 || r.Definition.Risk != nil {
		t.Fatal(r, err)
	}
	a = fixture(t, "minimal")
	a["definition"].(map[string]any)["params"] = map[string]any{"extra": float64(3)}
	r, err = Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, simpleScript)
	if err != nil || !hasProblem(r, "parameter_mismatch") || len(r.Problems) != 1 {
		t.Fatal(r, err)
	}
}

func TestProblemSourceNamesAndDeduplication(t *testing.T) {
	a := fixture(t, "minimal")
	a["definition"].(map[string]any)["params"] = map[string]any{"input_EMA_2": float64(5), "input_EMA": float64(4)}
	r, err := Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, simpleScript+"\nEMA=input.int(3)\ninput_EMA=input.int(4)")
	encoded, _ := json.Marshal(r.Problems)
	if err != nil || !hasProblem(r, "parameter_mismatch") || !strings.Contains(string(encoded), "EMA") || strings.Contains(string(encoded), "input_EMA_2") {
		t.Fatal(r, err)
	}
	a = fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["version"] = float64(2)
	d["timeframe"] = "1d"
	r, err = Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, simpleScript)
	if err != nil || len(r.Problems) == 0 {
		t.Fatal(r, err)
	}
	seen := map[[2]string]bool{}
	for _, p := range r.Problems {
		key := [2]string{p.ZH, p.EN}
		if seen[key] {
			t.Fatal("duplicate problem", p)
		}
		seen[key] = true
	}
}

type stopError string

func (e stopError) Error() string                { return "private model stop message" }
func (e stopError) StructuredStopReason() string { return string(e) }
func TestUnavailableAndTerminalStops(t *testing.T) {
	for _, reason := range []struct{ reason, code string }{{"max_tokens", "too_large"}, {"refusal", "not_translated"}} {
		m := &fakeModel{err: stopError(reason.reason)}
		r, err := Import(context.Background(), m, simpleScript)
		if err != nil || !hasProblem(r, reason.code) || m.calls != 1 || strings.Contains(fmt.Sprint(r.Problems), "private") {
			t.Fatal(r, err, m.calls)
		}
	}
	for _, failure := range []error{errors.New("private model details"), context.Canceled, context.DeadlineExceeded, stopError("unknown")} {
		r, err := Import(context.Background(), &fakeModel{err: failure}, simpleScript)
		if !errors.Is(err, ErrUnavailable) || !errors.Is(err, failure) || len(r.Problems) > 0 || err.Error() != ErrUnavailable.Error() {
			t.Fatal(r, err)
		}
	}
	if _, err := Import(context.Background(), nil, simpleScript); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	var script strings.Builder
	script.WriteString(simpleScript)
	for i := 0; i < 65; i++ {
		fmt.Fprintf(&script, "\np%d=input.int(1)", i)
	}
	m := &fakeModel{}
	r, err := Import(context.Background(), m, script.String())
	if err != nil || !hasProblem(r, "too_many_inputs") || m.calls != 0 {
		t.Fatal(r, err, m.calls)
	}
}

func TestUnsupportedReasonUsesLongestSourceToken(t *testing.T) {
	script := simpleScript + "\nma=ta.ema(close,5)\n// trailing unsupported line"
	a := fixture(t, "minimal")
	a["unsupported"] = []any{map[string]any{"line": float64(3), "reason": "uses ta.ema here"}, map[string]any{"line": float64(4), "reason": "unexpressible"}}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) != 2 || r.Problems[0].Construct != "ta.ema" || r.Problems[1].Construct != "unsupported" || m.calls != 1 {
		t.Fatal(r, err, m.calls)
	}
}

func TestNormalizedDeclaredSeriesAndRiskGates(t *testing.T) {
	for _, name := range []string{"趋势", "EMA"} {
		script := simpleScript + "\n" + name + "=close>open"
		s := scanBackground(script)
		bound := s.aliases[name]
		for _, seriesName := range []string{bound, bound + "_2", name + "_1", name + "_bad"} {
			a := fixture(t, "minimal")
			a["definition"].(map[string]any)["series"] = []any{map[string]any{"name": seriesName, "type": "boolean", "expr": true}}
			m := &fakeModel{answers: []map[string]any{a}}
			r, err := Import(context.Background(), m, script)
			accepted := strategy.ValidName(seriesName) && !strings.HasSuffix(seriesName, "_bad")
			if err != nil || (len(r.Problems) == 0) != accepted {
				t.Fatal(seriesName, r, err)
			}
		}
	}
	base := "strategy(\"T\")\natr=ta.atr(14)\nsignal=close>open\nvar float locked=na\nif signal\n    locked := atr\n    strategy.entry(\"L\",strategy.long)\n"
	for _, body := range []string{
		"    unrelated=close\n    strategy.exit(\"X\",stop=unrelated)",
		"    distance=locked>close\n    strategy.exit(\"X\",stop=close)",
		"    if signal\n        strategy.exit(\"X\",stop=locked)",
		"    if strategy.position_size>signal\n        strategy.exit(\"X\",stop=locked)",
	} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, base+"if na(locked)\n"+body)
		found := false
		for _, p := range r.Problems {
			if p.Construct == "var" {
				found = true
			}
		}
		if err != nil || !found || m.calls != 0 {
			t.Fatal(r, err, m.calls)
		}
	}
	a := fixture(t, "minimal")
	r, err := Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, "strategy(\"T\")\nstrategy.entry(\"S\",strategy.short)")
	if err != nil || !hasProblem(r, "long_mismatch") {
		t.Fatal(r, err)
	}
}

func TestInlineInputProblemUsesSourceCall(t *testing.T) {
	script := simpleScript + "\nx=1+input.int(3)"
	scanned := scanBackground(script)
	params := map[string]any{}
	for name := range scanned.defaults {
		params[name] = float64(2)
	}
	a := fixture(t, "minimal")
	a["definition"].(map[string]any)["params"] = params
	r, err := Import(context.Background(), &fakeModel{answers: []map[string]any{a}}, script)
	raw, _ := json.Marshal(r.Problems)
	if err != nil || !hasProblem(r, "parameter_mismatch") || !strings.Contains(string(raw), "input.int") || strings.Contains(string(raw), "input_3_") {
		t.Fatal(r, err)
	}
}

func TestTypedATRAndRiskDeclarations(t *testing.T) {
	for _, tc := range []struct{ name, file string }{{"core-v2", "Capital41_Core_Strategy_v2.pine"}, {"fusion-v3", "Capital41_Fusion_Core_Strategy_v3.pine"}} {
		raw, err := os.ReadFile("../../../third_party/capital41/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		script := strings.ReplaceAll(string(raw), "atr = ta.atr(atrLen)", "float atr = ta.atr(atrLen)")
		script = strings.ReplaceAll(script, "atrStop = entryAtr *", "float atrStop = entryAtr *")
		script = strings.ReplaceAll(script, "atrTP   = atrStop *", "float atrTP   = atrStop *")
		script = strings.ReplaceAll(script, "entryAtr * atrStopMult", "entryAtr * (atrStopMult)")
		if script == string(raw) || !strings.Contains(script, "float atr =") {
			t.Fatal("fixture did not gain an explicit ATR type")
		}
		m := &fakeModel{answers: []map[string]any{fixture(t, tc.name)}}
		r, err := Import(context.Background(), m, script)
		if err != nil || len(r.Problems) > 0 || m.calls != 1 {
			t.Fatal(tc.name, r, err, m.calls)
		}
	}
}

func TestParamsAndDeclarationsShareOneNamespace(t *testing.T) {
	script := simpleScript + "\nEMA=input.int(3)\ninput_EMA=close"
	scanned := scanBackground(script)
	if scanned.bindings["EMA"] != "input_EMA_2" || scanned.aliases["EMA"] != scanned.bindings["EMA"] || scanned.aliases["input_EMA"] != "input_EMA" {
		t.Fatal(scanned.bindings, scanned.aliases)
	}
	a := fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["params"] = map[string]any{scanned.bindings["EMA"]: float64(3)}
	d["series"] = []any{map[string]any{"name": scanned.aliases["input_EMA"], "type": "number", "expr": "close"}}
	d["long"] = map[string]any{"entry": []any{">", scanned.aliases["input_EMA"], scanned.bindings["EMA"]}, "exit": false}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) > 0 || m.calls != 1 {
		t.Fatal(r, err, m.calls)
	}
}
