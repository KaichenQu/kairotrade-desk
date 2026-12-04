package importer

import "math"

func callArgument(args []statement, name string, position int) statement {
	work := statementWork(args)
	for _, arg := range args {
		work.check()
		if len(arg) > 2 && arg[0].text == name && arg[1].text == "=" {
			return arg[2:]
		}
	}
	if position >= 0 && position < len(args) {
		arg := args[position]
		if len(arg) < 2 || arg[1].text != "=" {
			return arg
		}
	}
	return nil
}

func exitEntryID(args []statement, sides map[string]string) (string, bool) {
	work := statementWork(args)
	from := callArgument(args, "from_entry", 1)
	if from == nil && len(sides) == 1 {
		for id, side := range sides {
			work.check()
			return id, sideMask(side) != 0
		}
	}
	return literalID(from)
}

func entryDirections(ss []statement, presentation map[int]bool) map[string]string {
	work := statementWork(ss)
	sides := map[string]string{}
	for si, s := range ss {
		work.check()
		if presentation[si] {
			continue
		}
		for i, t := range s {
			work.check()
			if t.text != "strategy.entry" || i+1 >= len(s) || s[i+1].text != "(" {
				continue
			}
			args := arguments(s[i+2 : callEnd(s, i+1)])
			id, side := callArgument(args, "id", 0), callArgument(args, "direction", 1)
			if len(id) == 1 && id[0].literal && len(side) == 1 {
				key := stringValue(id[0].value)
				if previous, exists := sides[key]; exists && previous != side[0].text {
					sides[key] = ""
				} else if !exists {
					sides[key] = side[0].text
				}
			}
		}
	}
	return sides
}

type riskTerm struct {
	valid, average, fixed bool
	locks, sign           int
	factor                float64
	coefficient           float64
	params                map[symbol]int
	lock                  symbol
	lockLine              int
}

type bracketParser struct {
	statements []statement
	views      []scopeView
	risk       riskScan
	cache      map[symbol]riskTerm
	headers    map[riskHeaderKey]riskHeaderResult
}

// Only a fill-price anchor plus/minus a linear ATR product is a bracket.
// Scoped declarations are expanded once, so aliases cannot hide other operands.
func (p *bracketParser) parse(s statement, view scopeView) riskTerm {
	work := s.work()
	position := 0
	var sum, product, factor func() riskTerm
	factor = func() riskTerm {
		work.check()
		if position >= len(s) {
			return riskTerm{}
		}
		t := s[position]
		position++
		if t.text == "(" {
			v := sum()
			if position >= len(s) || s[position].text != ")" {
				return riskTerm{}
			}
			position++
			return v
		}
		if t.text == "+" || t.text == "-" {
			v := factor()
			if v.average {
				return riskTerm{}
			}
			if t.text == "-" {
				v.factor = -v.factor
				v.coefficient = -v.coefficient
			}
			return v
		}
		if value, ok := numeric(statement{t}); ok {
			return riskTerm{valid: true, factor: value, coefficient: value, fixed: true}
		}
		if t.text == "strategy.position_avg_price" {
			return riskTerm{valid: true, average: true}
		}
		id, ok := resolve(view, t.text)
		if !ok {
			return riskTerm{}
		}
		if value, ok := p.risk.values[id]; ok {
			return value
		}
		if p.risk.locked[id] {
			return riskTerm{valid: true, locks: 1, factor: 1, coefficient: 1, lock: id, lockLine: t.line}
		}
		if !p.risk.tainted[id] && !p.risk.aliases[id] {
			return riskTerm{}
		}
		if cached, ok := p.cache[id]; ok {
			return cached
		}
		d, ok := statementDeclaration(p.statements[id.statement])
		if !ok {
			return riskTerm{}
		}
		value := p.parse(d.rhs, p.views[id.statement])
		p.cache[id] = value
		return value
	}
	product = func() riskTerm {
		work.check()
		left := factor()
		for position < len(s) && (s[position].text == "*" || s[position].text == "/") {
			work.check()
			op := s[position].text
			position++
			right := factor()
			if !left.valid || !right.valid || left.average || right.average {
				return riskTerm{}
			}
			if op == "/" {
				if right.locks != 0 || !right.fixed || right.factor == 0 {
					return riskTerm{}
				}
				left.factor /= right.factor
				left.coefficient /= right.coefficient
			} else {
				if left.locks+right.locks > 1 {
					return riskTerm{}
				}
				left.factor *= right.factor
				left.coefficient *= right.coefficient
				var valid bool
				left.params, valid = combineRiskParams(left.params, right.params, 1)
				if !valid {
					return riskTerm{}
				}
				if right.locks == 1 {
					left.lock = right.lock
					left.lockLine = right.lockLine
				}
				left.locks += right.locks
			}
			left.fixed = left.fixed && right.fixed
		}
		return left
	}
	sum = func() riskTerm {
		work.check()
		left := product()
		for position < len(s) && (s[position].text == "+" || s[position].text == "-") {
			work.check()
			op := s[position].text
			position++
			right := product()
			if left.valid && right.valid && left.fixed && right.fixed && !left.average && !right.average && left.locks == 0 && right.locks == 0 {
				if op == "+" {
					left.factor += right.factor
					left.coefficient += right.coefficient
				} else {
					left.factor -= right.factor
					left.coefficient -= right.coefficient
				}
				continue
			}
			if !left.valid || !right.valid || !left.average || left.sign != 0 || right.average || right.locks != 1 {
				return riskTerm{}
			}
			left = right
			left.average, left.sign = true, 1
			if op == "-" {
				left.sign = -1
			}
			if left.factor < 0 {
				left.factor = -left.factor
				left.coefficient = -left.coefficient
				left.sign = -left.sign
			}
		}
		return left
	}
	value := sum()
	if position != len(s) || math.IsInf(value.factor, 0) || math.IsNaN(value.factor) {
		return riskTerm{}
	}
	// A declaration snapshots its lock; expanding it cannot cross a later write.
	if value.locks == 1 && value.lockLine <= p.risk.lastWrites[value.lock] {
		return riskTerm{}
	}
	return value
}

func invalidBracketLegs(p *bracketParser, index int, args []statement) []string {
	work := statementWork(p.statements)
	views, risk := p.views, p.risk
	stop, limit := callArgument(args, "stop", -1), callArgument(args, "limit", -1)
	hasRisk := false
	for _, arg := range args {
		work.check()
		hasRisk = hasRisk || len(arg) >= 2 && arg[1].text == "=" && (arg[0].text == "stop" || arg[0].text == "limit")
	}
	if !hasRisk {
		return nil
	}
	side := ""
	if id, literal := exitEntryID(args, risk.sides); literal {
		side = risk.sides[id]
	}
	stopValue, limitValue := p.parse(stop, views[index]), p.parse(limit, views[index])
	bad := []string{}
	_, headerLine := headerEnabled(p, index, stopValue.lock, side)
	ancestors := headerLine == 0
	for _, leg := range []struct {
		name  string
		value riskTerm
		sign  int
	}{{"stop", stopValue, -1}, {"limit", limitValue, 1}} {
		work.check()
		expected := leg.sign
		if side == "strategy.short" {
			expected = -expected
		}
		v := leg.value
		if !ancestors || !v.valid || !v.average || v.locks != 1 || v.sign == 0 || v.factor <= 0 || side != "" && v.sign != expected {
			bad = append(bad, leg.name)
		}
	}
	if len(bad) == 0 {
		if stopValue.sign == limitValue.sign || stopValue.lock != limitValue.lock {
			return []string{"stop", "limit"}
		}
		reward := limitValue.factor / stopValue.factor
		if reward <= 0 || math.IsInf(reward, 0) {
			return []string{"limit"}
		}
	}
	return bad
}
