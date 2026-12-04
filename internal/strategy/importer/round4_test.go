package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"kairotrade/internal/strategy"
)

const shortLock = "if close<open\n    entryAtr := atr\n    strategy.entry(\"S\",strategy.short)\n"
const longBracket = "if not na(entryAtr)\n    strategy.exit(\"X\",\"L\",stop=AVG-entryAtr*2,limit=AVG+entryAtr*3)"
const shortBracket = "\nif not na(entryAtr)\n    strategy.exit(\"XS\",\"S\",stop=AVG+entryAtr*2,limit=AVG-entryAtr*3)"

func priceAnchors(s string) string {
	return strings.ReplaceAll(s, "AVG", "strategy.position_avg_price")
}

func TestOneRiskCoversEveryEntry(t *testing.T) {
	for _, tc := range []struct{ name, script, construct string }{
		{"long only bracket", bracketBase + shortLock + longBracket, "strategy.entry"},
		{"asymmetric literals", bracketBase + shortLock + longBracket + strings.ReplaceAll(shortBracket, "entryAtr*2", "entryAtr*1"), "strategy.exit"},
		{"short not locked", bracketBase + "if close<open\n    strategy.entry(\"S\",strategy.short)\n" + longBracket + shortBracket, "strategy.exit"},
		{"different ATR", strings.ReplaceAll(bracketBase, "enter=close>open", "other=ta.atr(50)\nenter=close>open") + strings.ReplaceAll(shortLock, "entryAtr := atr", "entryAtr := other") + longBracket + shortBracket, "strategy.exit"},
		{"no from entry", bracketBase + shortLock + strings.ReplaceAll(longBracket, `"X","L",`, `"X",`), "strategy.exit"},
		{"unknown from entry", bracketBase + strings.ReplaceAll(longBracket, `"X","L",`, `"X","Long",`), "strategy.exit"},
		{"ambiguous id", bracketBase + strings.ReplaceAll(shortLock, `"S"`, `"L"`) + longBracket, "strategy.exit"},
		{"duplicate exit", bracketBase + longBracket + "\n" + strings.ReplaceAll(longBracket, `"X"`, `"X2"`), "strategy.exit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := priceAnchors(tc.script)
			line := strings.Count(script[:strings.LastIndex(script, tc.construct)], "\n") + 1
			refuseAt(t, script, tc.construct, line)
		})
	}
	for _, s := range []string{bracketBase + longBracket, bracketBase + shortLock + longBracket + shortBracket} {
		assertSourceScan(t, priceAnchors(s), true)
	}
	assertC41Scans(t)
}

func TestRiskParamIdentityAndEnabledTerms(t *testing.T) {
	for _, tc := range []struct{ name, prefix, stop, target, gate string }{
		{"independent SL TP", "slMult=input.float(2)\ntpMult=input.float(3)\n", "entryAtr*slMult", "entryAtr*tpMult", "not na(entryAtr)"},
		{"scaled param", "m=input.float(2)\n", "entryAtr*m*1.5", "entryAtr*m*1.5*2", "not na(entryAtr)"},
		{"negative param", "m=input.float(-2)\n", "entryAtr*(-m)", "entryAtr*(-m)*2", "not na(entryAtr)"},
		{"two bools", "useA=input.bool(true)\nuseB=input.bool(true)\n", "entryAtr*2", "entryAtr*3", "useA and useB and not na(entryAtr)"},
		{"negated bool", "off=input.bool(false)\n", "entryAtr*2", "entryAtr*3", "not off and not na(entryAtr)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := priceAnchors(bracketBase + tc.prefix + "if " + tc.gate + "\n    strategy.exit(\"X\",\"L\",stop=AVG-" + tc.stop + ",limit=AVG+" + tc.target + ")")
			m := &fakeModel{}
			r, err := Import(context.Background(), m, script)
			if err != nil || len(r.Problems) == 0 || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
			assertC41Scans(t)
		})
	}
	for _, tc := range []struct{ prefix, stop, target string }{
		{"", "entryAtr*2", "entryAtr*2*1.5"},
		{"", "entryAtr*(1+3)/2", "entryAtr*(1+3)/2*1.5"},
		{"k=input.float(2)\nrr=input.float(1.5)\n", "entryAtr*k", "entryAtr*k*rr"},
		{"k=input.float(2)\nrr=input.float(1.5)\ndistance=entryAtr*k\n", "distance", "distance*rr"},
	} {
		assertSourceScan(t, priceAnchors(bracketBase+tc.prefix+"if not na(entryAtr)\n    strategy.exit(\"X\",\"L\",stop=AVG-"+tc.stop+",limit=AVG+"+tc.target+")"), true)
	}
	script := priceAnchors(bracketBase + shortLock + "useL=input.bool(true)\nuseS=input.bool(true)\n" + strings.ReplaceAll(longBracket, "if not", "if useL and not") + strings.ReplaceAll(shortBracket, "if not", "if useS and not"))
	refuseAt(t, script, "strategy.exit", strings.Count(script[:strings.LastIndex(script, "strategy.exit")], "\n")+1)
}

func TestRiskIsDerivedInsteadOfAnswered(t *testing.T) {
	raw := readPine(t, "Capital41_Core_Strategy_v2.pine")
	baseline, err := Import(context.Background(), &fakeModel{answers: []map[string]any{fixture(t, "core-v2")}}, raw)
	if err != nil || len(baseline.Problems) > 0 {
		t.Fatal(baseline, err)
	}
	for _, risk := range []map[string]any{
		nil,
		{"atr": "atr_1", "stop_multiplier": float64(1), "reward_risk": float64(9), "enabled": true, "relock_on_signal": true},
		{"atr": "atr_1", "stop_multiplier": "rrTarget", "reward_risk": "atrStopMult", "enabled": false, "relock_on_signal": false},
	} {
		a := fixture(t, "core-v2")
		a["definition"].(map[string]any)["risk"] = risk
		m := &fakeModel{answers: []map[string]any{a}}
		got, err := Import(context.Background(), m, raw)
		b, _ := json.Marshal(baseline.Rules)
		g, _ := json.Marshal(got.Rules)
		if err != nil || len(got.Problems) > 0 || m.calls != 1 || string(b) != string(g) {
			t.Fatal(got, err, m.calls)
		}
	}
	a := fixture(t, "core-v2")
	for _, s := range a["definition"].(map[string]any)["series"].([]any) {
		series := s.(map[string]any)
		if series["name"] == "atr_1" {
			series["expr"] = []any{"atr", float64(50)}
		}
	}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, raw)
	if err != nil || !hasProblem(r, "risk_mismatch") || m.calls != 2 {
		t.Fatal(r, err, m.calls)
	}
}

func TestBracketAnchorAliases(t *testing.T) {
	for _, code := range []string{
		"longStop=AVG-entryAtr*2\nlongTP=AVG+entryAtr*3\nif strategy.position_size>0\n    strategy.exit(\"X\",\"L\",stop=longStop,limit=longTP)",
		"if strategy.position_size>0\n    entryPrice=AVG\n    strategy.exit(\"X\",\"L\",stop=entryPrice-entryAtr*2,limit=entryPrice+entryAtr*3)",
		"ep=AVG\nstop=ep-entryAtr*2\ntarget=ep+entryAtr*3\nstrategy.exit(\"X\",\"L\",stop=stop,limit=target)",
	} {
		scanned := scanBackground(priceAnchors(bracketBase + code))
		inline := scanBackground(priceAnchors(bracketBase + longBracket))
		if len(scanned.problems) > 0 || scanned.expectedRisk == nil || !sameRiskAtom(scanned.expectedRisk.stop, inline.expectedRisk.stop) || !sameRiskAtom(scanned.expectedRisk.reward, inline.expectedRisk.reward) {
			t.Fatal(scanned.problems, scanned.expectedRisk)
		}
	}
	script := priceAnchors(bracketBase + "ep=AVG\nif close<ep\n    strategy.close(\"L\")\n" + longBracket)
	refuseAt(t, script, "strategy.position_avg_price", 8)
	assertC41Scans(t)
}

func TestPositionGuardsMatchExitSide(t *testing.T) {
	for _, guard := range []string{"strategy.position_size==0", "strategy.position_size<0", "not (strategy.position_size!=0)"} {
		script := priceAnchors(bracketBase + strings.ReplaceAll(longBracket, "not na(entryAtr)", guard+" and not na(entryAtr)"))
		refuseAt(t, script, "strategy.position_size", 8)
	}
	script := bracketBase + "if strategy.position_size<0 and close<open\n    strategy.close(\"L\")"
	refuseAt(t, script, "strategy.position_size", 8)
	assertC41Scans(t)
}

func TestDuplicateStrategyArguments(t *testing.T) {
	script := priceAnchors(bracketBase + strings.ReplaceAll(longBracket, "limit=AVG+entryAtr*3)", "limit=AVG+entryAtr*3,limit=low)"))
	refuseAt(t, script, "strategy.exit.limit", 9)
}

func TestBidiTitleControlsRefuseBeforeModel(t *testing.T) {
	for _, runeValue := range []rune{'\u061c', '\u200e', '\u202e', '\u2069'} {
		m := &fakeModel{}
		r, err := Import(context.Background(), m, "strategy(title=\"a"+string(runeValue)+"bc\")\nstrategy.entry(\"L\",strategy.long)")
		if err != nil || !hasProblem(r, "title_too_long") || m.calls != 0 {
			t.Fatal(r, err, m.calls)
		}
	}
}

func TestCallBindingsDoNotOccupyModelSplitNames(t *testing.T) {
	r := scanBackground(simpleScript + "\nx=math.abs(math.max(close,open)*2)")
	for key, value := range r.aliases {
		if strings.HasPrefix(key, "expression@") {
			if _, err := strconv.Atoi(value[strings.LastIndexByte(value, '_')+1:]); err == nil {
				t.Fatal(value)
			}
		}
	}
	for a, first := range r.aliases {
		for b, second := range r.aliases {
			if a == b {
				continue
			}
			if strings.HasPrefix(second, first+"_") {
				suffix := strings.TrimPrefix(second, first+"_")
				if _, err := fmt.Sscan(suffix, new(uint64)); err == nil {
					t.Fatal(first, second)
				}
			}
		}
	}
	if !strings.Contains(systemPrompt, "end column is the start of the last token") {
		t.Fatal(systemPrompt)
	}
}

func TestRiskAliasChainScanBound(t *testing.T) {
	var b strings.Builder
	b.WriteString(bracketBase)
	b.WriteString("d=entryAtr\n")
	for i := 1; i < 4400; i++ {
		b.WriteString("d=d\n")
	}
	for i := 0; i < 290; i++ {
		b.WriteString("strategy.exit(\"X\",\"L\",stop=AVG-d*2,limit=AVG+d*3)\n")
	}
	script := priceAnchors(b.String())
	if len(script) > strategy.MaxDocumentBytes-2 {
		t.Fatal(len(script))
	}
	script += "//" + strings.Repeat("x", strategy.MaxDocumentBytes-len(script)-2)
	r := scanWithinWork(t, script)
	if len(r.problems) == 0 {
		t.Fatal(len(script), r.problems)
	}
	testAdditionalRiskScanBounds(t)
	testScopeScanBounds(t)
	testIndexedScanBounds(t)
}

func TestEqualDefaultsDoNotMergeRiskParams(t *testing.T) {
	script := priceAnchors(bracketBase + "lm=input.float(2)\nsm=input.float(2)\n" + shortLock + strings.ReplaceAll(strings.ReplaceAll(longBracket, "entryAtr*2", "entryAtr*lm"), "entryAtr*3", "entryAtr*lm*1.5") + strings.ReplaceAll(strings.ReplaceAll(shortBracket, "entryAtr*2", "entryAtr*sm"), "entryAtr*3", "entryAtr*sm*1.5"))
	refuseAt(t, script, "strategy.exit", strings.Count(script[:strings.LastIndex(script, "strategy.exit")], "\n")+1)
}

func TestDerivedRiskUsesBoundParamNamesAndLiteralLengths(t *testing.T) {
	for _, prefix := range []string{"EMA=input.float(2)\nrr=input.float(1.5)\n", "period=input.int(14)\nEMA=input.float(2)\nrr=input.float(1.5)\n"} {
		script := bracketBase
		length := any(float64(14))
		if strings.HasPrefix(prefix, "period") {
			script = strings.ReplaceAll(script, "ta.atr(14)", "ta.atr(period)")
			script = strings.ReplaceAll(script, "atr=ta.atr(period)", "period=input.int(14)\natr=ta.atr(period)")
			prefix = strings.TrimPrefix(prefix, "period=input.int(14)\n")
			length = "period"
		}
		script = priceAnchors(script + prefix + "if not na(entryAtr)\n    distance=entryAtr*EMA\n    strategy.exit(\"X\",\"L\",stop=AVG-distance,limit=AVG+distance*rr)")
		s := scanBackground(script)
		if len(s.problems) > 0 {
			t.Fatal(s.problems)
		}
		a := fixture(t, "minimal")
		d := a["definition"].(map[string]any)
		d["params"] = s.defaults
		d["series"] = []any{map[string]any{"name": "atr_1", "type": "number", "expr": []any{"atr", length}}}
		d["risk"] = map[string]any{"atr": "atr_1", "stop_multiplier": float64(1), "reward_risk": float64(9), "enabled": false, "relock_on_signal": false}
		m := &fakeModel{answers: []map[string]any{a}}
		r, err := Import(context.Background(), m, script)
		if err != nil || len(r.Problems) > 0 || m.calls != 1 || r.Definition.Risk.StopMultiplier != "input_EMA" || r.Definition.Risk.RewardRisk != "rr" || r.Definition.Risk.Enabled != true || r.Definition.Risk.RelockOnSignal != true {
			t.Fatal(r, err, m.calls)
		}
	}
}

func TestInlineRiskATRLengthHasNoIgnoredTail(t *testing.T) {
	for _, suffix := range []string{"*2", "*0+28"} {
		script := priceAnchors(strings.ReplaceAll(bracketBase, "ta.atr(14)", "ta.atr(input.int(14)"+suffix+")") + longBracket)
		refuseAt(t, script, "strategy.exit", 9)
	}
	script := priceAnchors(strings.ReplaceAll(bracketBase, "ta.atr(14)", "ta.atr(input.int(14))") + longBracket)
	s := scanBackground(script)
	if len(s.problems) > 0 || s.expectedRisk == nil {
		t.Fatal(s.problems)
	}
	a := fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["params"] = s.defaults
	d["series"] = []any{map[string]any{"name": "atr_1", "type": "number", "expr": []any{"atr", s.expectedRisk.length.expression(s)}}}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) > 0 || m.calls != 1 || r.Definition.Risk == nil {
		t.Fatal(r, err, m.calls)
	}
}

func TestBracketLockReadsFollowEveryEntryWrite(t *testing.T) {
	for _, tc := range []struct{ prefix, exit string }{
		{"stop=AVG-entryAtr*2\ntarget=AVG+entryAtr*3\n", "strategy.exit(\"X\",\"L\",stop=stop,limit=target)"},
		{"distance=entryAtr*2\n", "strategy.exit(\"X\",\"L\",stop=AVG-distance,limit=AVG+distance*1.5)"},
		{"snapshot=entryAtr\n", "if not na(snapshot)\n    strategy.exit(\"X\",\"L\",stop=AVG-entryAtr*2,limit=AVG+entryAtr*3)"},
	} {
		script := priceAnchors(strings.Replace(bracketBase, "if enter", tc.prefix+"if enter", 1) + tc.exit)
		line := strings.Count(script[:strings.LastIndex(script, "strategy.exit")], "\n") + 1
		if strings.HasPrefix(tc.exit, "if ") {
			line--
		}
		refuseAt(t, script, "strategy.exit", line)
	}
	script := priceAnchors(bracketBase + "distance=entryAtr*2\n" + shortLock + "strategy.exit(\"X\",\"L\",stop=AVG-distance,limit=AVG+distance*1.5)" + shortBracket)
	refuseAt(t, script, "strategy.exit", 12)
	script = priceAnchors(strings.Replace(bracketBase, "if enter", longBracket+"\nif enter", 1))
	refuseAt(t, script, "strategy.exit", 5)
	// The fill price is unchanged by signal-time ATR relocking.
	script = priceAnchors(strings.Replace(bracketBase, "if enter", "ep=AVG\nif enter", 1) + strings.ReplaceAll(longBracket, "AVG", "ep"))
	assertSourceScan(t, script, true)
	assertC41Scans(t)
}
