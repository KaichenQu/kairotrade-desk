package strategy

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func expr(op string, args ...any) Expr { return append([]any{op}, args...) }
func simple() Definition {
	return Definition{Version: 1, Name: "Test", Timeframe: "30m", Source: Source{URL: "https://example.test/strategy", Commit: "abc", Path: "test.pine", Author: "Test", License: "MIT"}, Params: map[string]Expr{}, Series: []Series{}, Long: &Side{Entry: false, Exit: false}}
}
func TestValidationRejections(t *testing.T) {
	tests := []struct {
		name, reason string
		change       func(*Definition)
	}{
		{"version", "must be 1", func(d *Definition) { d.Version = 2 }},
		{"name", "required", func(d *Definition) { d.Name = " " }},
		{"timeframe", "only 30m", func(d *Definition) { d.Timeframe = "1h" }},
		{"operator", "unknown operator", func(d *Definition) { d.Long.Entry = expr("request.security", "close", float64(1)) }},
		{"arity", "wrong arity", func(d *Definition) { d.Long.Entry = expr("not", true, false) }},
		{"numeric condition", "expected boolean", func(d *Definition) { d.Long.Entry = float64(1) }},
		{"boolean number", "expected number", func(d *Definition) { d.Long.Entry = expr(">", true, float64(0)) }},
		{"unknown name", "undeclared name", func(d *Definition) { d.Long.Entry = "missing" }},
		{"cycle", "reference cycle", func(d *Definition) { d.Series = []Series{{"a", "number", "b"}, {"b", "number", "a"}} }},
		{"forward", "earlier series", func(d *Definition) { d.Series = []Series{{"a", "number", "b"}, {"b", "number", float64(1)}} }},
		{"zero length", "positive integer", func(d *Definition) { d.Series = []Series{{"a", "number", expr("sma", "close", float64(0))}} }},
		{"negative length", "positive integer", func(d *Definition) { d.Series = []Series{{"a", "number", expr("rma", "close", float64(-2))}} }},
		{"fraction length", "positive integer", func(d *Definition) {
			d.Params["n"] = 2.5
			d.Series = []Series{{"a", "number", expr("ema", "close", "n")}}
		}},
		{"series length", "positive integer", func(d *Definition) {
			d.Series = []Series{{"a", "number", float64(2)}, {"b", "number", expr("rsi", "close", "a")}}
		}},
		{"computed length", "positive integer", func(d *Definition) {
			d.Series = []Series{{"a", "number", expr("atr", expr("+", float64(1), float64(2)))}}
		}},
		{"offset zero", "literal positive integer", func(d *Definition) { d.Long.Entry = expr("na", expr("prev", "close", float64(0))) }},
		{"offset fractional", "literal positive integer", func(d *Definition) { d.Long.Entry = expr("na", expr("prev", "close", float64(1.5))) }},
		{"offset negative", "literal positive integer", func(d *Definition) { d.Long.Entry = expr("na", expr("prev", "close", float64(-1))) }},
		{"offset cap", "at most 500", func(d *Definition) { d.Long.Entry = expr("na", expr("prev", "close", float64(501))) }},
		{"offset param", "literal positive integer", func(d *Definition) { d.Params["n"] = float64(1); d.Long.Entry = expr("na", expr("prev", "close", "n")) }},
		{"prev expression", "prev requires a name", func(d *Definition) { d.Long.Entry = expr("na", expr("prev", float64(1), float64(1))) }},
		{"prev unknown", "undeclared name", func(d *Definition) { d.Long.Entry = expr("prev", "missing", float64(1)) }},
		{"depth", "depth exceeds 32", func(d *Definition) {
			var x Expr = true
			for range 33 {
				x = expr("not", x)
			}
			d.Long.Entry = x
		}},
		{"nodes", "more than 200 nodes", func(d *Definition) {
			var tree func(int) Expr
			tree = func(n int) Expr {
				if n == 0 {
					return true
				}
				return expr("and", tree(n-1), tree(n-1))
			}
			d.Long.Entry = tree(7)
		}},
		{"history nodes", "more than 200 nodes", func(d *Definition) {
			var tree func(int) Expr
			tree = func(n int) Expr {
				if n == 0 {
					return expr("na", expr("prev", "close", float64(1)))
				}
				return expr("and", tree(n-1), tree(n-1))
			}
			d.Long.Entry = tree(6)
		}},
		{"series count", "more than 64 series", func(d *Definition) {
			for i := range 65 {
				d.Series = append(d.Series, Series{fmt.Sprint("s", i), "number", float64(1)})
			}
		}},
		{"size", "64 KB", func(d *Definition) { d.Name = strings.Repeat("x", MaxDocumentBytes) }},
		{"param", "finite number or boolean", func(d *Definition) { d.Params["x"] = "string" }},
		{"nonfinite", "not JSON", func(d *Definition) { d.Params["x"] = math.Inf(1) }},
		{"bad name", "invalid name", func(d *Definition) { d.Params["not a name"] = true }},
		{"reserved", "reserved name", func(d *Definition) { d.Params["close"] = float64(1) }},
		{"series type", "number or boolean", func(d *Definition) { d.Series = []Series{{"s", "string", true}} }},
		{"malformed", "prefix array", func(d *Definition) { d.Long.Entry = nil }},
		{"empty expression", "prefix array", func(d *Definition) { d.Long.Entry = []any{} }},
		{"nonstring operator", "unknown operator", func(d *Definition) { d.Long.Entry = expr("and", true, []any{float64(1)}) }},
		{"if types", "branches have type mismatch", func(d *Definition) { d.Long.Entry = expr("if", true, true, float64(1)) }},
		{"equality types", "comparison type mismatch", func(d *Definition) { d.Long.Entry = expr("==", true, float64(1)) }},
		{"risk series", "numeric series", func(d *Definition) { d.Risk = &Risk{ATR: "close", StopMultiplier: float64(1), RewardRisk: float64(1)} }},
		{"risk factor", "positive numeric", func(d *Definition) {
			d.Series = []Series{{"atrValue", "number", float64(1)}}
			d.Risk = &Risk{ATR: "atrValue", StopMultiplier: float64(-1), RewardRisk: true, Enabled: float64(1)}
		}},
		{"risk enabled", "boolean literal", func(d *Definition) {
			d.Series = []Series{{"atrValue", "number", float64(1)}}
			d.Risk = &Risk{ATR: "atrValue", StopMultiplier: float64(1), RewardRisk: float64(1), Enabled: float64(1)}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := simple()
			tt.change(&d)
			v := Validate(d)
			if v.OK() || !strings.Contains(v.Error(), tt.reason) {
				t.Fatalf("want %q, got %v", tt.reason, v)
			}
			if _, err := Evaluate(d, nil); err == nil {
				t.Fatal("Evaluate accepted invalid definition")
			}
		})
	}
}
func TestDecodeAndAllProblems(t *testing.T) {
	for _, input := range []string{"null", "[]", "true", "{", `{} {}`, strings.Repeat(" ", MaxDocumentBytes+1)} {
		if _, err := Decode([]byte(input)); err == nil {
			t.Fatalf("accepted %q", input[:min(len(input), 30)])
		}
	}
	raw, _ := json.Marshal(simple())
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	m["future"] = true
	m["version"] = float64(2)
	m["timeframe"] = "5m"
	m["source"].(map[string]any)["extra"] = true
	m["long"].(map[string]any)["extra"] = true
	m["series"] = []any{map[string]any{"name": "s", "type": "number", "expr": float64(1), "extra": true}}
	raw, _ = json.Marshal(m)
	d, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := Validate(d)
	if len(v.Problems) != 6 {
		t.Fatalf("got %d problems: %s", len(v.Problems), v.Error())
	}
}
func TestUnknownFieldsRequireWholeNames(t *testing.T) {
	for _, path := range []string{"top", "source", "long", "short", "risk", "series"} {
		t.Run(path, func(t *testing.T) {
			raw, _ := json.Marshal(CoreV2())
			var object map[string]any
			_ = json.Unmarshal(raw, &object)
			switch path {
			case "top":
				object["name timeframe"] = true
			case "source":
				object["source"].(map[string]any)["url commit"] = true
			case "long", "short":
				object[path].(map[string]any)["entry exit"] = true
			case "risk":
				object["risk"].(map[string]any)["atr stop_multiplier"] = true
			case "series":
				object["series"].([]any)[0].(map[string]any)["name type"] = true
			}
			raw, _ = json.Marshal(object)
			for _, direct := range []bool{false, true} {
				var d Definition
				var err error
				if direct {
					err = json.Unmarshal(raw, &d)
				} else {
					d, err = Decode(raw)
				}
				if err != nil {
					t.Fatal(err)
				}
				validation := Validate(d)
				if validation.OK() || !strings.Contains(validation.Error(), "unknown field") {
					t.Fatalf("path %s direct=%v: %s", path, direct, validation.Error())
				}
			}
		})
	}
	var d Definition
	if err := json.Unmarshal([]byte(`{"name":"`+strings.Repeat("x", MaxDocumentBytes)+`"}`), &d); err == nil {
		t.Fatal("direct JSON unmarshal bypassed size bound")
	}
}

func TestWarmupAndFeedback(t *testing.T) {
	d := CoreV2()
	if v := Validate(d); !v.OK() || v.Warmup != 16 {
		t.Fatalf("core validation warmup=%d problems=%s", v.Warmup, v.Error())
	}
	d = simple()
	d.Params["n"] = float64(3)
	d.Series = []Series{{"smooth", "number", expr("rma", expr("sma", "close", "n"), float64(2))}, {"old", "number", expr("prev", "smooth", float64(2))}}
	if v := Validate(d); !v.OK() || v.Warmup != 5 {
		t.Fatalf("nested warmup: %+v", v)
	}
	d = simple()
	d.Series = []Series{{"counter", "number", expr("if", expr("na", expr("prev", "counter", float64(1))), float64(1), expr("+", expr("prev", "counter", float64(1)), float64(1)))}, {"flag", "boolean", expr("not", expr("prev", "flag", float64(1)))}}
	r, err := Evaluate(d, makeBars(10))
	if err != nil {
		t.Fatal(err)
	}
	if r.Series["counter"] != float64(10) || r.Series["flag"] != false {
		t.Fatal(r.Series)
	}
	d.Params["huge"] = float64(1000)
	d.Series = []Series{{"a", "number", expr("sma", "close", "huge")}}
	if _, err := Evaluate(d, makeBars(2)); err != nil {
		t.Fatal(err)
	}
}
func FuzzDefinitionNeverPanics(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add(coreDefinition)
	f.Add([]byte(`{"series":[{"expr":["prev",{},0]}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Decode(data)
		if err != nil {
			return
		}
		_ = Validate(d)
		_, _ = Evaluate(d, makeBars(3))
		_ = Describe(d)
	})
}

func TestIndicatorCapsAndStable(t *testing.T) {
	for _, param := range []bool{false, true} {
		d := simple()
		var length Expr = float64(1001)
		if param {
			d.Params["lookback"] = length
			length = "lookback"
		}
		d.Series = []Series{{"metric", "number", expr("highest", "low", length)}}
		v := Validate(d)
		if v.OK() || !strings.Contains(v.Error(), "exceeds 1000") || param && !strings.Contains(v.Error(), "params.lookback") {
			t.Fatal(v.Error())
		}
	}
	d := cappedDefinition()
	if v := Validate(d); !v.OK() {
		t.Fatal(v.Error())
	}
	d.Long.Entry = expr(">", expr("ema", "close", float64(2)), float64(0))
	if v := Validate(d); v.OK() || !strings.Contains(v.Error(), "256 indicator calls") {
		t.Fatal(v.Error())
	}
	d = CoreV2()
	v := Validate(d)
	if !v.OK() || v.Warmup != 16 || v.Stable != 216 {
		t.Fatalf("core warmup=%d stable=%d problems=%s", v.Warmup, v.Stable, v.Error())
	}
	d.Risk.RelockOnSignal = float64(1)
	if v := Validate(d); v.OK() || !strings.Contains(v.Error(), "risk.relock_on_signal") {
		t.Fatal(v.Error())
	}
}
func TestReservedNamesAndDescribe(t *testing.T) {
	names := []string{"true", "FALSE", "na", "NaN", "NAN", "nan", "Inf", "inf", "INF", "Infinity", "infinity", "INFINITY", "OPEN", "High", "LOW", "Close", "VOLUME"}
	for op := range arities {
		if op != "abs" && op != "max" && op != "min" {
			names = append(names, strings.ToUpper(op))
		}
	}
	for _, name := range names {
		for _, param := range []bool{false, true} {
			d := simple()
			if param {
				d.Params[name] = true
			} else {
				d.Series = []Series{{name, "boolean", true}}
			}
			v := Validate(d)
			if v.OK() || !strings.Contains(v.Error(), "reserved name") {
				t.Fatalf("name=%s param=%v: %s", name, param, v.Error())
			}
		}
	}
	d := simple()
	d.Series = []Series{{"false", "boolean", expr(">", "close", float64(0))}, {"setup", "boolean", expr("and", expr(">", "close", float64(1e9)), expr("not", "false"))}}
	if Describe(d) != nil {
		t.Fatal("misleading reserved-name description accepted")
	}
}
func TestDuplicateKeysAndHTTPS(t *testing.T) {
	for _, input := range []string{
		`{"version":2,"version":1}`,
		`{"version":1,"\u0076ersion":1}`,
		`{"source":{"url":"https://a","url":"https://b"}}`,
		`{"params":{"lookback":1,"lookback":2}}`,
		`{"long":{"entry":true,"entry":false}}`,
		`{"short":{"exit":true,"exit":false}}`,
		`{"risk":{"enabled":true,"enabled":false}}`,
		`{"series":[{"name":"a","name":"b"}]}`,
		`{"series":[{"expr":["if",{"a":1,"a":2},1,2]}]}`,
	} {
		if _, err := Decode([]byte(input)); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
			t.Fatalf("%s: %v", input, err)
		}
		var d Definition
		if err := json.Unmarshal([]byte(input), &d); err == nil {
			t.Fatal("direct decoding accepted duplicate keys")
		}
	}
	for _, url := range []string{"http://example.test", "javascript:alert(1)", "HTTPS://example.test"} {
		d := simple()
		d.Source.URL = url
		if v := Validate(d); v.OK() || !strings.Contains(v.Error(), "https://") {
			t.Fatal(v.Error())
		}
	}
	d := CoreV2()
	if d.Source.Copyright != "Copyright (c) 2026 Capital41" {
		t.Fatal(d.Source)
	}
	d.Source.Copyright = ""
	if !Validate(d).OK() {
		t.Fatal("copyright must remain optional")
	}
}

func TestNonFiniteLiteralNamesCannotBeDescribed(t *testing.T) {
	for _, name := range []string{"NaN", "nAn", "Inf", "iNF", "Infinity", "iNfInItY"} {
		d := simple()
		d.Series = []Series{{name, "number", "close"}, {"setup", "boolean", expr(">", "close", name)}}
		if v := Validate(d); v.OK() || !strings.Contains(v.Error(), "reserved name") {
			t.Fatal(name, v.Error())
		}
		if Describe(d) != nil {
			t.Fatalf("misleading %s description accepted", name)
		}
	}
}
