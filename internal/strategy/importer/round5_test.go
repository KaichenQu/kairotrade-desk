package importer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/strategy"
)

func testAdditionalRiskScanBounds(t *testing.T) {
	exit := priceAnchors("    strategy.exit(\"X\",\"L\",stop=AVG-entryAtr*2,limit=AVG+entryAtr*3)\n")
	flat := "if not na(entryAtr)" + strings.Repeat(" and strategy.position_size != 0", 1500) + "\n"
	nested := "if " + strings.Repeat("(", 1000) + "not na(entryAtr)" + strings.Repeat(" and strategy.position_size != 0)", 1000) + "\n"
	fillExits := func(header string) string {
		prefix := bracketBase + header
		return prefix + strings.Repeat(exit, (strategy.MaxDocumentBytes-len(prefix)-2)/len(exit))
	}
	chain := priceAnchors(bracketBase + shortLock + strings.ReplaceAll(longBracket, "not na(entryAtr)", "strategy.position_size > 0") + strings.ReplaceAll(shortBracket, "if not na(entryAtr)", "else if strategy.position_size < 0"))
	deepGuard := func(guard string) string {
		return strings.Replace(chain, guard, strings.Repeat("(", 32000)+guard+strings.Repeat(")", 32000), 1)
	}
	for _, tc := range []struct {
		name, script string
		accepted     bool
	}{
		{"many alias reads", priceAnchors(bracketBase + "ep=AVG\nstrategy.exit(\"X\",\"L\",stop=ep-entryAtr*2,limit=ep+entryAtr*3" + strings.Repeat("-ep", 21600) + ")\n"), false},
		{"flat header many exits", fillExits(flat), false},
		{"nested header many exits", fillExits(nested), false},
		{"accepted flat header", bracketBase + flat + exit, true},
		{"accepted nested header", bracketBase + nested + exit, true},
		{"accepted deep first guard", deepGuard("strategy.position_size > 0"), true},
		{"accepted deep else-if guard", deepGuard("strategy.position_size < 0"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.script) > strategy.MaxDocumentBytes-2 {
				t.Fatal(len(tc.script))
			}
			script := tc.script + "//" + strings.Repeat("x", strategy.MaxDocumentBytes-len(tc.script)-2)
			r := scanWithinWork(t, script)
			if (len(r.problems) == 0) != tc.accepted {
				t.Fatal(len(script), r.problems)
			}
		})
	}
}

func assertLiteralImportedRisk(t *testing.T, script string) {
	t.Helper()
	script = priceAnchors(script)
	a := fixture(t, "minimal")
	d := a["definition"].(map[string]any)
	d["series"] = []any{map[string]any{"name": "atr_1", "type": "number", "expr": []any{"atr", float64(14)}}}
	if !strings.Contains(script, "strategy.long") {
		delete(d, "long")
	}
	if strings.Contains(script, "strategy.short") {
		d["short"] = map[string]any{"entry": true, "exit": false}
	}
	m := &fakeModel{answers: []map[string]any{a}}
	r, err := Import(context.Background(), m, script)
	if err != nil || len(r.Problems) != 0 || m.calls != 1 || r.Definition.Risk == nil {
		t.Fatal(r, err, m.calls)
	}
	if risk := r.Definition.Risk; risk.StopMultiplier != float64(2) || risk.RewardRisk != float64(1.5) || risk.Enabled != true {
		t.Fatal(risk)
	}
}

func TestElseIfBracketGuards(t *testing.T) {
	prefix := bracketBase + shortLock
	chain := "if strategy.position_size > 0\n    strategy.exit(\"XL\",\"L\",stop=AVG-entryAtr*2,limit=AVG+entryAtr*3)\nelse if strategy.position_size < 0\n    strategy.exit(\"XS\",\"S\",stop=AVG+entryAtr*2,limit=AVG-entryAtr*3)\n"
	assertLiteralImportedRisk(t, prefix+chain)
	assertLiteralImportedRisk(t, prefix+strings.ReplaceAll(strings.ReplaceAll(chain, "if strategy.position_size > 0", "if (strategy.position_size > 0)"), "if strategy.position_size < 0", "if (strategy.position_size < 0)"))
	body := strings.ReplaceAll(strings.ReplaceAll(chain, "entryAtr*2", "distance"), "entryAtr*3", "distance*1.5")
	outer := "if not na(entryAtr)\n    distance=entryAtr*2\n    " + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\n    ")
	assertLiteralImportedRisk(t, prefix+outer)
	for _, code := range []string{
		strings.Replace(chain, "else if strategy.position_size < 0", "else", 1),
		strings.Replace(chain, "if strategy.position_size > 0", "if close>open", 1),
		strings.Replace(chain, "else if strategy.position_size < 0", "else if strategy.position_size > 0", 1),
		strings.Replace(chain, "if strategy.position_size > 0", "if strategy.position_size != 0", 1),
		strings.Replace(chain, "if strategy.position_size > 0", "if strategy.position_size > 0 and true", 1),
		chain + "else\n    strategy.entry(\"L\",strategy.long)\n",
	} {
		assertSourceScan(t, priceAnchors(prefix+code), false)
	}
	assertC41Scans(t)
}

func TestSingleEntryBracketWithoutFromEntry(t *testing.T) {
	code := strings.ReplaceAll(longBracket, `"X","L",`, `"X",`)
	assertLiteralImportedRisk(t, bracketBase+code)
	assertLiteralImportedRisk(t, bracketBase+strings.ReplaceAll(code, "not na(entryAtr)", "strategy.position_size>0"))
	assertLiteralImportedRisk(t, bracketBase+strings.ReplaceAll(shortLock, `"S",strategy.short`, `"L",strategy.long`)+code)
	short := strings.ReplaceAll(bracketBase, `"L",strategy.long`, `"S",strategy.short`)
	assertLiteralImportedRisk(t, short+strings.ReplaceAll(shortBracket, `"XS","S",`, `"XS",`))
	for _, script := range []string{
		bracketBase + shortLock + code,
		bracketBase + strings.ReplaceAll(shortLock, `"S",strategy.short`, `"L2",strategy.long`) + code,
		bracketBase + strings.ReplaceAll(longBracket, `"X","L",`, `"X",from_entry="nope",`),
	} {
		assertSourceScan(t, priceAnchors(script), false)
	}
}

func TestRiskReconstructionPrecedesValidationAndRepairs(t *testing.T) {
	raw := readPine(t, "Capital41_Core_Strategy_v2.pine")
	baseline, err := Import(context.Background(), &fakeModel{answers: []map[string]any{fixture(t, "core-v2")}}, raw)
	if err != nil || len(baseline.Problems) > 0 {
		t.Fatal(baseline, err)
	}
	for _, junk := range []any{map[string]any{"atr": "nope"}, "ignored", []any{"ignored"}} {
		a := fixture(t, "core-v2")
		a["definition"].(map[string]any)["risk"] = junk
		m := &fakeModel{answers: []map[string]any{a}}
		r, err := Import(context.Background(), m, raw)
		want, _ := json.Marshal(baseline.Rules)
		got, _ := json.Marshal(r.Rules)
		if err != nil || len(r.Problems) > 0 || m.calls != 1 || string(want) != string(got) {
			t.Fatal(r, err, m.calls)
		}
	}
	for _, repaired := range []bool{true, false} {
		wrong := fixture(t, "core-v2")
		for _, item := range wrong["definition"].(map[string]any)["series"].([]any) {
			series := item.(map[string]any)
			if series["name"] == "atr_1" {
				series["expr"] = []any{"atr", float64(14)}
			}
		}
		second := wrong
		if repaired {
			second = fixture(t, "core-v2")
		}
		m := &fakeModel{answers: []map[string]any{wrong, second}}
		m.check = func(_, user string, _ map[string]any) {
			if m.calls == 2 && !strings.Contains(user, `"code":"risk_mismatch"`) {
				t.Fatal(user)
			}
		}
		r, err := Import(context.Background(), m, raw)
		if err != nil || m.calls != 2 || (len(r.Problems) == 0) != repaired {
			t.Fatal(r, err, m.calls)
		}
		if repaired {
			want, _ := json.Marshal(baseline.Rules)
			got, _ := json.Marshal(r.Rules)
			if string(want) != string(got) {
				t.Fatal(r.Rules)
			}
		} else if len(r.Problems) != 1 || r.Problems[0] != invalid("risk_mismatch", core.Copy("风控配置与脚本不一致。", "Risk configuration differs from script.")) {
			t.Fatal(r.Problems)
		}
	}
}

func TestConditionalATRIsNotALockSource(t *testing.T) {
	script := "strategy(\"T\")\nvar float entryAtr=na\nif close>open\n    a2=ta.atr(14)\n    if close>close[1]\n        entryAtr := a2\n        strategy.entry(\"L\",strategy.long)\nif not na(entryAtr)\n    strategy.exit(\"X\",\"L\",stop=AVG-entryAtr*2,limit=AVG+entryAtr*3)\n"
	m := &fakeModel{}
	r, err := Import(context.Background(), m, priceAnchors(script))
	if err != nil || len(r.Problems) == 0 || m.calls != 0 {
		t.Fatal(r, err, m.calls)
	}
	assertC41Scans(t)
}
