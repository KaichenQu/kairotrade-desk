package strategy

import (
	"fmt"
	"strconv"
	"strings"
)

// Rule's direction and kind are stable translation keys. Expression uses price
// names, numeric params and conventional function notation. Series rules are
// bindings for names retained in long expressions, so no condition is omitted.
type Rule struct {
	Direction  string    `json:"direction"` // long, short, both
	Kind       string    `json:"kind"`      // series, entry, exit, risk
	Name       string    `json:"name,omitempty"`
	Expression string    `json:"expression,omitempty"`
	Risk       *RiskRule `json:"risk,omitempty"`
}

// RiskRule is data for bilingual presentation; no explanatory prose is emitted.
type RiskRule struct {
	ATR            string  `json:"atr"` // Series supplying Trade.RiskATR.
	StopMultiplier float64 `json:"stop_multiplier"`
	RewardRisk     float64 `json:"reward_risk"`
	Enabled        bool    `json:"enabled"`
	RelockOnSignal bool    `json:"relock_on_signal"`
	Fill           string  `json:"fill"`
	BothInBar      string  `json:"both_in_bar"`
}

func Describe(d Definition) []Rule {
	if !Validate(d).OK() {
		return nil
	}
	bindings := map[string]Expr{}
	for _, s := range d.Series {
		bindings[s.Name] = s.Expr
	}
	var render func(Expr, bool, *int) string
	render = func(x Expr, expand bool, budget *int) string {
		*budget--
		if name, ok := x.(string); ok {
			if p, ok := d.Params[name]; ok {
				return fmt.Sprint(p)
			}
			if expr, ok := bindings[name]; ok && expand && *budget > 0 {
				return render(expr, false, budget)
			}
			return name
		}
		if n, ok := x.(float64); ok {
			return strconv.FormatFloat(n, 'g', -1, 64)
		}
		if b, ok := x.(bool); ok {
			return strconv.FormatBool(b)
		}
		a := x.([]any)
		op := a[0].(string)
		if op == "if" {
			if condition, ok := static(d, a[1]).(bool); ok {
				branch := a[3]
				if condition {
					branch = a[2]
				}
				return render(branch, expand, budget)
			}
		}
		if op == "prev" {
			return fmt.Sprintf("%s[%g]", render(a[1], false, budget), a[2])
		}
		parts := make([]string, len(a)-1)
		for i, child := range a[1:] {
			parts[i] = render(child, expand, budget)
		}
		switch op {
		case "+", "-", "*", "/", ">", ">=", "<", "<=", "==", "!=", "and", "or":
			return "(" + parts[0] + " " + op + " " + parts[1] + ")"
		case "abs", "max", "min":
			return strings.ToUpper(op) + "(" + strings.Join(parts, ", ") + ")"
		case "not":
			return "not (" + parts[0] + ")"
		default:
			return strings.ToUpper(op) + "(" + strings.Join(parts, ", ") + ")"
		}
	}
	text := func(x Expr, expand bool) string { budget := 2000; return render(x, expand, &budget) }
	rules := []Rule{}
	for _, s := range d.Series {
		rules = append(rules, Rule{Direction: "both", Kind: "series", Name: s.Name, Expression: text(s.Expr, false)})
	}
	for _, s := range []struct {
		name string
		side *Side
	}{{"long", d.Long}, {"short", d.Short}} {
		if s.side != nil {
			rules = append(rules, Rule{Direction: s.name, Kind: "entry", Expression: text(s.side.Entry, true)}, Rule{Direction: s.name, Kind: "exit", Expression: text(s.side.Exit, true)})
		}
	}
	if r := d.Risk; r != nil {
		enabled, relock := true, false
		if r.Enabled != nil {
			enabled = static(d, r.Enabled).(bool)
		}
		if r.RelockOnSignal != nil {
			relock = static(d, r.RelockOnSignal).(bool)
		}
		for _, side := range []struct {
			direction string
			present   bool
		}{{"long", d.Long != nil}, {"short", d.Short != nil}} {
			if side.present {
				rules = append(rules, Rule{Direction: side.direction, Kind: "risk", Risk: &RiskRule{ATR: r.ATR, StopMultiplier: static(d, r.StopMultiplier).(float64), RewardRisk: static(d, r.RewardRisk).(float64), Enabled: enabled, RelockOnSignal: relock, Fill: "next_open", BothInBar: "stop"}})
			}
		}
	}
	return rules
}
