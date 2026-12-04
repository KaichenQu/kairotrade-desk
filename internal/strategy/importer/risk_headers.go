package importer

import "strings"

const (
	longPosition  uint8 = 1
	shortPosition uint8 = 2
)

func tokenNegations(s statement) []bool {
	work := s.work()
	negated, pending := false, false
	stack := []bool{}
	states := make([]bool, len(s))
	for i, t := range s {
		work.check()
		states[i] = negated != pending
		switch t.text {
		case "not":
			pending = !pending
		case "(":
			stack = append(stack, negated)
			negated = negated != pending
			pending = false
		case ")":
			if len(stack) > 0 {
				negated = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
			pending = false
		default:
			pending = false
		}
	}
	return states
}

func positionGuardSide(s statement, index int, sides uint8, negated bool) bool {
	if sides == 0 || negated || !positionGuard(s, index) {
		return false
	}
	switch s[index+1].text {
	case "!=":
		return true
	case ">":
		return sides == longPosition
	case "<":
		return sides == shortPosition
	}
	return false
}

func sideMask(side string) uint8 {
	switch side {
	case "strategy.long":
		return longPosition
	case "strategy.short":
		return shortPosition
	}
	return 0
}

func literalID(value statement) (string, bool) {
	if len(value) == 1 && value[0].literal {
		return stringValue(value[0].value), true
	}
	return "", false
}

// Else-if position guards are redundant with the negation of earlier opposite
// signs. Other conditions and bare else branches keep their implicit gate.
func riskCondition(ss []statement, index int) statement {
	work := statementWork(ss)
	s := ss[index]
	if s[0].text == "if" {
		return s
	}
	guardSign := func(condition statement) uint8 {
		work.check()
		for len(condition) > 1 && condition[0].text == "(" && condition[len(condition)-1].text == ")" {
			work.check()
			condition = condition[1 : len(condition)-1]
		}
		if len(condition) != 3 || !positionGuard(condition, 0) {
			return 0
		}
		switch condition[1].text {
		case ">":
			return longPosition
		case "<":
			return shortPosition
		}
		return 0
	}
	if len(s) < 3 || s[0].text != "else" || s[1].text != "if" {
		return nil
	}
	seen := guardSign(s[2:])
	if seen == 0 {
		return nil
	}
	for j := index - 1; j >= 0; j-- {
		work.check()
		previous := ss[j]
		if previous[0].column > s[0].column {
			continue
		}
		if previous[0].column != s[0].column {
			return nil
		}
		start := 1
		if len(previous) > 1 && previous[0].text == "else" && previous[1].text == "if" {
			start = 2
		} else if previous[0].text != "if" {
			return nil
		}
		sign := guardSign(previous[start:])
		if sign == 0 || seen&sign != 0 {
			return nil
		}
		if start == 1 {
			return s[1:]
		}
		seen |= sign
	}
	return nil
}

func exitPositionSides(ss []statement, views []scopeView, presentation map[int]bool, sides map[string]string) map[int]uint8 {
	work := statementWork(ss)
	allowed := map[int]uint8{}
	for i, s := range ss {
		work.check()
		if riskCondition(ss, i) == nil || presentation[i] {
			continue
		}
		end := blockEnd(ss, i)
		bodyEnd, split := end, true
		for end < len(ss) && ss[end][0].column == s[0].column && ss[end][0].text == "else" {
			work.check()
			next := blockEnd(ss, end)
			if split && riskCondition(ss, end) == nil {
				for j := end + 1; j < next; j++ {
					work.check()
					if presentation[j] {
						continue
					}
					for k, t := range ss[j] {
						work.check()
						if (t.text == "strategy.exit" || t.text == "strategy.close") && k+1 < len(ss[j]) && ss[j][k+1].text == "(" {
							split = false
						}
					}
				}
			}
			end = next
		}
		valid, mask := true, uint8(0)
		for j := i + 1; j < end; j++ {
			work.check()
			if presentation[j] {
				continue
			}
			for k, t := range ss[j] {
				work.check()
				if t.text == "strategy.entry" {
					valid = false
				}
				if (t.text != "strategy.close" && t.text != "strategy.exit") || k+1 >= len(ss[j]) || ss[j][k+1].text != "(" {
					continue
				}
				args := arguments(ss[j][k+2 : callEnd(ss[j], k+1)])
				id, literal := literalID(callArgument(args, "id", 0))
				if t.text == "strategy.exit" {
					id, literal = exitEntryID(args, sides)
				}
				bit := sideMask(sides[id])
				valid = valid && literal && bit != 0
				if !split || j < bodyEnd {
					mask |= bit
				}
			}
		}
		if valid {
			allowed[i] = mask
		}
	}
	reads := sourceReads(ss, views, presentation)
	cache := map[symbol]uint8{}
	var targets func(symbol) uint8
	targets = func(id symbol) uint8 {
		work.check()
		if mask, found := cache[id]; found {
			return mask
		}
		mask := uint8(0)
		for _, use := range reads[id] {
			work.check()
			s := ss[use.statement]
			if riskCondition(ss, use.statement) != nil && allowed[use.statement] != 0 {
				mask |= allowed[use.statement]
				continue
			}
			d, declaration := statementDeclaration(s)
			if !declaration || strings.ContainsAny(texts(d.rhs), "?:") {
				cache[id] = 0
				return 0
			}
			next := targets(symbol{use.statement, d.name})
			if next == 0 {
				cache[id] = 0
				return 0
			}
			mask |= next
		}
		cache[id] = mask
		return mask
	}
	for i, s := range ss {
		work.check()
		d, ok := statementDeclaration(s)
		if ok && strings.Contains(texts(d.rhs), "strategy.position_size") && !strings.ContainsAny(texts(d.rhs), "?:") {
			allowed[i] = targets(symbol{i, d.name})
		}
	}
	return allowed
}

type riskGate struct {
	op          string
	left, right *riskGate
	id          symbol
	boolean     bool
	index       int
}

type riskHeaderKey struct {
	statement int
	lock      symbol
	side      string
}

type riskHeaderResult struct {
	enabled riskAtom
	line    int
}

func headerEnabled(p *bracketParser, statementIndex int, lock symbol, side string) (riskAtom, int) {
	work := statementWork(p.statements)
	if p.headers == nil {
		p.headers = map[riskHeaderKey]riskHeaderResult{}
	}
	result := riskAtom{literal: true}
	for j := p.risk.parents[statementIndex]; j >= 0; j = p.risk.parents[j] {
		work.check()
		key := riskHeaderKey{j, lock, side}
		cached, found := p.headers[key]
		if !found {
			cached.enabled, cached.line = headerCondition(p, j, lock, side)
			p.headers[key] = cached
		}
		if cached.line != 0 {
			return riskAtom{}, cached.line
		}
		combined, valid := combineEnabled(result, cached.enabled)
		if !valid {
			return riskAtom{}, p.statements[j][0].line
		}
		result = combined
	}
	return result, 0
}

func headerCondition(p *bracketParser, j int, lock symbol, side string) (riskAtom, int) {
	work := statementWork(p.statements)
	bools := p.risk.bools
	s := riskCondition(p.statements, j)
	if s == nil {
		return riskAtom{}, p.statements[j][0].line
	}
	pos := 1
	var expression, term func() *riskGate
	term = func() *riskGate {
		work.check()
		if pos >= len(s) {
			return nil
		}
		t, index := s[pos], pos
		pos++
		switch t.text {
		case "not":
			return &riskGate{op: "not", left: term()}
		case "(":
			n := expression()
			if pos >= len(s) || s[pos].text != ")" {
				return nil
			}
			pos++
			return n
		case "true", "false":
			return &riskGate{op: "literal", boolean: t.text == "true"}
		case "na":
			if pos+2 >= len(s) || s[pos].text != "(" || s[pos+2].text != ")" {
				return nil
			}
			id, found := resolve(p.views[j], s[pos+1].text)
			if !found {
				return nil
			}
			pos += 3
			return &riskGate{op: "na", id: id, index: index}
		case "strategy.position_size":
			if !positionGuard(s, index) {
				return nil
			}
			pos += 2
			return &riskGate{op: "position", index: index}
		default:
			id, found := resolve(p.views[j], t.text)
			if found && bools[id] {
				return &riskGate{op: "param", id: id}
			}
		}
		return nil
	}
	expression = func() *riskGate {
		work.check()
		left := term()
		for pos < len(s) && s[pos].text == "and" {
			work.check()
			pos++
			left = &riskGate{op: "and", left: left, right: term()}
		}
		return left
	}
	root := expression()
	var reduce func(*riskGate, bool) (riskAtom, bool)
	reduce = func(n *riskGate, negated bool) (riskAtom, bool) {
		work.check()
		if n == nil {
			return riskAtom{}, false
		}
		switch n.op {
		case "not":
			return reduce(n.left, !negated)
		case "literal":
			return riskAtom{literal: n.boolean != negated}, true
		case "param":
			return riskAtom{parameter: n.id, isParam: true}, !negated
		case "na":
			value := p.parse(s[n.index+2:n.index+3], p.views[j])
			return riskAtom{literal: true}, negated && value.valid && !value.average && value.locks == 1 && value.lock == lock
		case "position":
			index := n.index + len(p.statements[j]) - len(s)
			return riskAtom{literal: true}, !negated && positionGuardSide(s, n.index, sideMask(side), p.risk.negations[j][index])
		case "and":
			if negated {
				return riskAtom{}, false
			}
			a, ok := reduce(n.left, false)
			if !ok {
				return riskAtom{}, false
			}
			b, ok := reduce(n.right, false)
			if !ok {
				return riskAtom{}, false
			}
			return combineEnabled(a, b)
		}
		return riskAtom{}, false
	}
	value, valid := reduce(root, false)
	if !valid || pos != len(s) {
		return riskAtom{}, s[0].line
	}
	return value, 0
}

func combineEnabled(a, b riskAtom) (riskAtom, bool) {
	if !a.isParam {
		if a.literal == false {
			return a, true
		}
		return b, true
	}
	if !b.isParam {
		if b.literal == false {
			return b, true
		}
		return a, true
	}
	return a, a.parameter == b.parameter
}
