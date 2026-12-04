package importer

import (
	"math"
)

type riskAtom struct {
	parameter symbol
	isParam   bool
	literal   any
}

type lockAssignment struct{ lock, atr symbol }

type scannedRisk struct {
	length, stop, reward, enabled riskAtom
}

func combineRiskParams(a, b map[symbol]int, sign int) (map[symbol]int, bool) {
	if len(a) == 0 && len(b) == 0 {
		return nil, true
	}
	result := map[symbol]int{}
	for id, count := range a {
		result[id] = count
	}
	for id, count := range b {
		result[id] += sign * count
		if result[id] == 0 {
			delete(result, id)
		}
		// A stop has one param and a limit has at most stop * reward.
		if result[id] > 2 || result[id] < -2 {
			return nil, false
		}
	}
	return result, len(result) <= 2
}

func numericRiskAtom(value riskTerm) (riskAtom, bool) {
	if !value.valid || math.IsNaN(value.coefficient) || math.IsInf(value.coefficient, 0) || value.coefficient <= 0 {
		return riskAtom{}, false
	}
	if len(value.params) == 0 {
		return riskAtom{literal: value.coefficient}, true
	}
	if len(value.params) == 1 && value.coefficient == 1 {
		for id, count := range value.params {
			if count == 1 {
				return riskAtom{parameter: id, isParam: true}, true
			}
		}
	}
	return riskAtom{}, false
}

func sameRiskAtom(a, b riskAtom) bool {
	if a.isParam || b.isParam {
		return a.isParam && b.isParam && a.parameter == b.parameter
	}
	if x, ok := a.literal.(float64); ok {
		y, ok := b.literal.(float64)
		return ok && (x == y || math.Nextafter(x, y) == y)
	}
	return a.literal == b.literal
}

func (a riskAtom) expression(s scanResult) any {
	if a.isParam {
		return s.bindings[a.parameter.name]
	}
	return a.literal
}

type sourceUse struct{ statement, token int }

func sourceReads(ss []statement, views []scopeView, presentation map[int]bool) map[symbol][]sourceUse {
	work := statementWork(ss)
	reads := map[symbol][]sourceUse{}
	for j, s := range ss {
		work.check()
		if presentation[j] {
			continue
		}
		view := views[j]
		for k, t := range s {
			work.check()
			if !identifier(t.text) || view.labels[k] || view.binders[k] {
				continue
			}
			if id, found := resolve(readScope(view, k, view.signatureEnd), t.text); found {
				reads[id] = append(reads[id], sourceUse{j, k})
			}
		}
	}
	return reads
}

func anchorAliases(ss []statement, views []scopeView) map[symbol]bool {
	work := statementWork(ss)
	aliases := map[symbol]bool{}
	for i, s := range ss {
		work.check()
		d, ok := statementDeclaration(s)
		if !ok {
			continue
		}
		rhs := d.rhs
		for len(rhs) >= 2 && rhs[0].text == "(" && callEnd(rhs, 0) == len(rhs)-1 {
			work.check()
			rhs = rhs[1 : len(rhs)-1]
		}
		if len(rhs) == 1 {
			id, found := resolve(views[i], rhs[0].text)
			if rhs[0].text == "strategy.position_avg_price" || found && aliases[id] {
				aliases[symbol{i, d.name}] = true
			}
		}
	}
	return aliases
}

func exitLegReads(s statement) map[int]bool {
	work := s.work()
	reads := map[int]bool{}
	for i, t := range s {
		work.check()
		if t.text != "strategy.exit" || i+1 >= len(s) || s[i+1].text != "(" {
			continue
		}
		at := i + 2
		for _, arg := range arguments(s[i+2 : callEnd(s, i+1)]) {
			work.check()
			if len(arg) > 2 && arg[1].text == "=" && (arg[0].text == "stop" || arg[0].text == "limit") {
				for k := 2; k < len(arg); k++ {
					work.check()
					reads[at+k] = true
				}
			}
			at += len(arg) + 1
		}
	}
	return reads
}

func markBracketAliases(p *bracketParser) {
	work := statementWork(p.statements)
	for i, s := range p.statements {
		work.check()
		if p.risk.presentation[i] {
			continue
		}
		if d, ok := statementDeclaration(s); ok {
			value := p.parse(d.rhs, p.views[i])
			id := symbol{i, d.name}
			if value.valid {
				p.cache[id] = value
				if value.average {
					p.risk.aliases[id] = true
				}
			}
		}
	}
	reads := sourceReads(p.statements, p.views, p.risk.presentation)
	cache := map[symbol]bool{}
	legReads := map[int]map[int]bool{}
	var exitsOnly func(symbol) bool
	exitsOnly = func(id symbol) bool {
		work.check()
		if value, found := cache[id]; found {
			return value
		}
		valid := true
		for _, use := range reads[id] {
			work.check()
			s := p.statements[use.statement]
			if _, found := legReads[use.statement]; !found {
				legReads[use.statement] = exitLegReads(s)
			}
			if legReads[use.statement][use.token] {
				continue
			}
			d, declaration := statementDeclaration(s)
			if !declaration || !p.risk.aliases[symbol{use.statement, d.name}] || !exitsOnly(symbol{use.statement, d.name}) {
				valid = false
				break
			}
		}
		cache[id] = valid
		return valid
	}
	for id := range p.risk.aliases {
		work.check()
		if exitsOnly(id) {
			p.risk.declarations[id.statement] = true
		}
	}
}
