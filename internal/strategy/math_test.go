package strategy

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestNativeMathOperators(t *testing.T) {
	values := []float64{0, math.Copysign(0, -1), 1, -1, 1e-10, -1e-10, 5e-10, -5e-10, math.SmallestNonzeroFloat64, -math.SmallestNonzeroFloat64, math.MaxFloat64, -math.MaxFloat64, math.NaN()}
	literal := func(value float64) Expr {
		if math.IsNaN(value) {
			return expr("/", float64(0), float64(0))
		}
		return value
	}
	for _, op := range []string{"abs", "max", "min"} {
		for ai, a := range values {
			for bi, b := range values {
				t.Run(fmt.Sprintf("%s/%d/%d", op, ai, bi), func(t *testing.T) {
					d := simple()
					x := expr(op, "a", "b")
					want := math.Max(a, b)
					if op == "abs" {
						x, want = expr(op, "a"), math.Abs(a)
					} else if op == "min" {
						want = math.Min(a, b)
					}
					d.Series = []Series{{"a", "number", literal(a)}, {"b", "number", literal(b)}, {"result", "number", x}}
					r, err := Evaluate(d, makeBars(1))
					if err != nil {
						t.Fatal(err)
					}
					got, ok := r.Series["result"].(float64)
					if math.IsNaN(want) {
						if r.Series["result"] != nil {
							t.Fatal(r.Series, want)
						}
					} else if !ok || got != want || got == 0 && math.Signbit(got) != math.Signbit(want) {
						t.Fatal(got, want, math.Signbit(got), math.Signbit(want))
					}
				})
			}
		}
	}
}

func TestNativeMathValidationAndDescription(t *testing.T) {
	for _, op := range []string{"abs", "max", "min"} {
		d := simple()
		x := expr(op, "close", "open")
		if op == "abs" {
			x = expr(op, expr("-", "close", "open"))
		}
		d.Long.Entry = expr(">", x, float64(1))
		if v := Validate(d); !v.OK() {
			t.Fatal(v)
		}
		if rules := Describe(d); len(rules) == 0 || !strings.Contains(rules[0].Expression, strings.ToUpper(op)+"(") {
			t.Fatal(rules)
		}
		d.Long.Entry = expr(">", expr(op, true), float64(1))
		if Validate(d).OK() {
			t.Fatal("invalid operands accepted", op)
		}
		d.Long.Entry = expr(">", expr(op), float64(1))
		if Validate(d).OK() {
			t.Fatal("invalid arity accepted", op)
		}
	}
}

func TestNativeMathNamesKeepV1Compatibility(t *testing.T) {
	for _, name := range []string{"abs", "max", "min", "ABS", "MAX", "MIN"} {
		d := simple()
		d.Params[name] = float64(2)
		d.Long.Entry = expr(">", expr("abs", name), float64(1))
		if _, err := Evaluate(d, makeBars(1)); err != nil {
			t.Fatal("existing parameter name", name, err)
		}
		d.Params[name], d.Long.Entry = true, name
		if _, err := Evaluate(d, makeBars(1)); err != nil {
			t.Fatal("existing boolean name", name, err)
		}
		d.Long.Entry = expr(">", expr("abs", name), float64(1))
		delete(d.Params, name)
		d.Series = []Series{{name, "number", float64(2)}}
		if _, err := Evaluate(d, makeBars(1)); err != nil {
			t.Fatal("existing series name", name, err)
		}
		if !ValidName(name) || len(Describe(d)) == 0 {
			t.Fatal(name)
		}
	}
}
