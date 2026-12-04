package importer

import (
	"fmt"
	"math"

	"kairotrade/internal/core"
	"kairotrade/internal/strategy"
)

type riskCall struct {
	statement int
	args      []statement
}

func riskCalls(p *bracketParser, name string) []riskCall {
	work := statementWork(p.statements)
	calls := []riskCall{}
	for index, s := range p.statements {
		work.check()
		if p.risk.presentation[index] {
			continue
		}
		for i, t := range s {
			work.check()
			if t.text == name && i+1 < len(s) && s[i+1].text == "(" {
				calls = append(calls, riskCall{index, arguments(s[i+2 : callEnd(s, i+1)])})
			}
		}
	}
	return calls
}

func deriveRisk(p *bracketParser) (*scannedRisk, []Problem) {
	work := statementWork(p.statements)
	entries := riskCalls(p, "strategy.entry")
	exits := []riskCall{}
	for _, call := range riskCalls(p, "strategy.exit") {
		work.check()
		if callArgument(call.args, "stop", -1) != nil || callArgument(call.args, "limit", -1) != nil {
			exits = append(exits, call)
		}
	}
	problems := []Problem{}
	refuse := func(index int, construct string) {
		work.check()
		problems = append(problems, unsupported(construct, p.statements[index][0].line))
	}
	entryIDs := map[string][]riskCall{}
	for _, call := range entries {
		work.check()
		id, literal := literalID(callArgument(call.args, "id", 0))
		if !literal {
			refuse(call.statement, "strategy.entry")
			continue
		}
		entryIDs[id] = append(entryIDs[id], call)
	}
	exitIDs := map[string][]riskCall{}
	for _, call := range exits {
		work.check()
		id, literal := exitEntryID(call.args, p.risk.sides)
		if !literal || len(entryIDs[id]) == 0 {
			refuse(call.statement, "strategy.exit")
			continue
		}
		exitIDs[id] = append(exitIDs[id], call)
		if sideMask(p.risk.sides[id]) == 0 {
			refuse(call.statement, "strategy.exit")
		}
		if len(exitIDs[id]) > 1 {
			refuse(call.statement, "strategy.exit")
		}
	}
	for id, calls := range entryIDs {
		work.check()
		if len(exitIDs[id]) == 0 {
			for _, call := range calls {
				work.check()
				refuse(call.statement, "strategy.entry")
			}
		}
	}
	if len(problems) > 0 {
		return nil, deduplicate(problems)
	}
	var common lockAssignment
	haveLock := false
	for _, call := range entries {
		work.check()
		id, _ := literalID(callArgument(call.args, "id", 0))
		assignment, found := p.risk.entries[call.statement]
		if !found || haveLock && assignment != common {
			refuse(exitIDs[id][0].statement, "strategy.exit")
			continue
		}
		common, haveLock = assignment, true
	}
	if len(problems) > 0 || !haveLock {
		return nil, deduplicate(problems)
	}
	var expected *scannedRisk
	for _, call := range exits {
		work.check()
		id, _ := exitEntryID(call.args, p.risk.sides)
		stop := p.parse(callArgument(call.args, "stop", -1), p.views[call.statement])
		limit := p.parse(callArgument(call.args, "limit", -1), p.views[call.statement])
		stopAtom, valid := numericRiskAtom(stop)
		params, ratioValid := combineRiskParams(limit.params, stop.params, -1)
		reward := riskTerm{valid: ratioValid, coefficient: limit.coefficient / stop.coefficient, params: params}
		rewardAtom, rewardValid := numericRiskAtom(reward)
		enabled, line := headerEnabled(p, call.statement, common.lock, p.risk.sides[id])
		if line != 0 {
			problems = append(problems, unsupported("strategy.exit", line))
			continue
		}
		if !valid || !rewardValid || stop.lock != common.lock || limit.lock != common.lock {
			refuse(call.statement, "strategy.exit")
			continue
		}
		candidate := &scannedRisk{stop: stopAtom, reward: rewardAtom, enabled: enabled}
		if expected == nil {
			expected = candidate
		} else if !sameRiskAtom(expected.stop, candidate.stop) || !sameRiskAtom(expected.reward, candidate.reward) || !sameRiskAtom(expected.enabled, candidate.enabled) {
			refuse(call.statement, "strategy.exit")
		}
	}
	if len(problems) > 0 {
		return nil, deduplicate(problems)
	}
	atr, ok := statementDeclaration(p.statements[common.atr.statement])
	if !ok || len(atr.rhs) < 3 {
		return nil, []Problem{unsupported("strategy.exit", p.statements[exits[0].statement][0].line)}
	}
	args := arguments(atr.rhs[2:callEnd(atr.rhs, 1)])
	length := callArgument(args, "length", 0)
	value := p.parse(length, p.views[common.atr.statement])
	atom, valid := numericRiskAtom(value)
	if !valid && len(length) > 2 && length[1].text == "(" && callEnd(length, 1) == len(length)-1 && (length[0].text == "input.int" || length[0].text == "input") {
		input := arguments(length[2:callEnd(length, 1)])
		if number, numeric := numeric(callArgument(input, "defval", 0)); numeric {
			value.factor = number
			atom = riskAtom{isParam: true, parameter: symbol{common.atr.statement, fmt.Sprintf("input_%d_%d", length[0].line, length[0].column)}}
			valid = true
		}
	}
	if !valid || value.factor < 1 || value.factor > strategy.MaxIndicatorLength || math.Trunc(value.factor) != value.factor {
		return nil, []Problem{unsupported("strategy.exit", p.statements[exits[0].statement][0].line)}
	}
	expected.length = atom
	return expected, nil
}

func (s scanResult) setRisk(d *strategy.Definition) *Problem {
	mismatch := func() *Problem {
		p := invalid("risk_mismatch", core.Copy("风控配置与脚本不一致。", "Risk configuration differs from script."))
		return &p
	}
	if !s.risk {
		d.Risk = nil
		return nil
	}
	if s.expectedRisk == nil {
		return mismatch()
	}
	expected := s.expectedRisk
	length := expected.length.expression(s)
	atr := ""
	for _, series := range d.Series {
		expr, ok := series.Expr.([]any)
		if ok && series.Type == "number" && len(expr) == 2 && expr[0] == "atr" && expr[1] == length {
			atr = series.Name
			break
		}
	}
	if atr == "" {
		return mismatch()
	}
	d.Risk = &strategy.Risk{ATR: atr, StopMultiplier: expected.stop.expression(s), RewardRisk: expected.reward.expression(s), Enabled: expected.enabled.expression(s), RelockOnSignal: true}
	return nil
}
