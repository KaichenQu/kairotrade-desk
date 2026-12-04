package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/strategy"
)

func nestedScanInput(prefix, open, middle, close string) string {
	n := (strategy.MaxDocumentBytes - len(prefix) - len(middle) - 3) / (len(open) + len(close))
	return prefix + strings.Repeat(open, n) + middle + strings.Repeat(close, n) + "\n"
}

func testIndexedScanBounds(t *testing.T) {
	flat := bracketBase + "x=f("
	item, end := `input.string("a",options=["a","b"]),`, "1)\n"
	flat += strings.Repeat(item, (strategy.MaxDocumentBytes-len(flat)-len(end)-2)/len(item)) + end
	for _, tc := range []struct {
		name, script string
		accepted     bool
	}{
		{"nested string options", nestedScanInput(bracketBase+"x=", `input.string("a",options=[`, `"a"`, "])"), false},
		{"nested integer options", nestedScanInput(bracketBase+"x=", "input.int(1,options=[", `"a"`, "])"), false},
		{"nested grouped history", nestedScanInput(bracketBase+"x=", "(", "close", ")[1]"), false},
		{"nested indicator history", nestedScanInput(bracketBase+"x=", "ta.sma(", "close", ",2)[1]"), true},
		{"flat input options", flat, false},
		{"nested exits", nestedScanInput(bracketBase+`strategy.exit("X","L",stop=`, "strategy.exit(", "strategy.position_avg_price", ")") + ")", false},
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

func TestScanStopsAtDeadline(t *testing.T) {
	var source strings.Builder
	source.WriteString(bracketBase)
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&source, "var float lock%d=na\nif close>open\n    lock%d := atr\n    strategy.entry(\"L\",strategy.long)\n", i, i)
	}
	script := nestedScanInput(source.String()+"x=", "input.int(1,options=[", `"a"`, "])")
	script += "//" + strings.Repeat("x", strategy.MaxDocumentBytes-len(script)-2)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	m := &fakeModel{}
	start := time.Now()
	r, err := Import(ctx, m, script)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrUnavailable) || len(r.Problems) != 0 || m.calls != 0 || elapsed > 500*time.Millisecond {
		t.Fatal(r, err, m.calls, elapsed)
	}
	t.Logf("%d bytes stopped in %s", len(script), elapsed)
}

func TestC41CancellableScanIsUnchanged(t *testing.T) {
	raw := readPine(t, "Capital41_Core_Strategy_v2.pine")
	baseline, err := Import(context.Background(), &fakeModel{answers: []map[string]any{fixture(t, "core-v2")}}, raw)
	if err != nil || len(baseline.Problems) != 0 {
		t.Fatal(baseline, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	m := &fakeModel{answers: []map[string]any{fixture(t, "core-v2")}}
	r, err := Import(ctx, m, raw)
	want, _ := json.Marshal(baseline)
	got, _ := json.Marshal(r)
	if err != nil || len(r.Problems) != 0 || m.calls != 1 || string(want) != string(got) {
		t.Fatal(r, err, m.calls)
	}
}

func TestRoleDecisions(t *testing.T) {
	for _, tc := range []struct {
		source, read string
		helper       bool
	}{
		{"if(a) => a", "a", true},
		{"y=close\nx = y = 1", "y", false},
		{"var float entryAtr=na\nk=close\nk := entryAtr = 1", "entryAtr", false},
	} {
		ss, err := lex(tc.source, nil)
		if err != nil {
			t.Fatal(err)
		}
		views, _ := scopes(ss)
		last := len(ss) - 1
		if views[last].binders[2] != tc.helper || views[last].labels[2] {
			t.Fatal(tc.source, views[last].binders, views[last].labels)
		}
		if tc.helper {
			m := &fakeModel{}
			r, err := Import(context.Background(), m, "strategy(\"T\")\n"+tc.source+"\nstrategy.entry(\"L\",strategy.long)")
			if err != nil || len(r.Problems) == 0 || m.calls != 0 {
				t.Fatal(r, err, m.calls)
			}
			continue
		}
		reads := sourceReads(ss, views, nil)
		id, found := resolve(views[last], tc.read)
		if !found || len(reads[id]) != 1 || reads[id][0] != (sourceUse{last, 2}) || !containsTaint(ss[last][2:], views[last], map[symbol]bool{id: true}, 2) {
			t.Fatal(tc.source, reads)
		}
	}
}
