package importer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/strategy"
)

func testScopeScanBounds(t *testing.T) {
	fill := func(prefix, repeat, suffix string) string {
		prefix = bracketBase + prefix
		return prefix + strings.Repeat(repeat, (strategy.MaxDocumentBytes-len(prefix)-len(suffix)-2)/len(repeat)) + suffix
	}
	for _, tc := range []struct{ name, script string }{
		{"helper default", fill("f(a,b=1", "+1", ") => a\n")},
		{"math argument labels", fill("x=math.max(", "a=1,", "a=1)\n")},
		{"helper argument labels", fill("f(a) => a\nx=f(", "a=1,", "a=1)\n")},
		{"input argument labels", fill("k=input.float(2", ",group=\"a\"", ")\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := tc.script + "//" + strings.Repeat("x", strategy.MaxDocumentBytes-len(tc.script)-2)
			r := scanWithinWork(t, script)
			if len(r.problems) != 0 {
				t.Fatal(len(script), r.problems)
			}
		})
	}
}

func TestScopeTokenRoles(t *testing.T) {
	for _, tc := range []struct {
		source          string
		labels, binders []int
	}{
		{"f(float a,b=math.max(x=1,y=2),c=3) => a", []int{5, 9, 13, 18}, []int{0, 3, 5, 18}},
		{"x=math.max(a=1, (b=2), c=3)", []int{4, 14}, []int{0}},
		{"var float x = input.float(defval=2,group=\"a\")", []int{6, 10}, []int{2}},
		{"for i=0 to 2", nil, []int{1}},
		{"if (close=open)", nil, nil},
	} {
		ss, err := lex(tc.source, nil)
		if err != nil || len(ss) != 1 {
			t.Fatal(ss, err)
		}
		views, _ := scopes(ss)
		for name, roles := range map[string]struct {
			got  []bool
			want []int
		}{"labels": {views[0].labels, tc.labels}, "binders": {views[0].binders, tc.binders}} {
			wanted := make([]bool, len(ss[0]))
			for _, i := range roles.want {
				wanted[i] = true
			}
			for i := range wanted {
				if roles.got[i] != wanted[i] {
					t.Fatalf("%s %s token %d (%s): got %t want %t", tc.source, name, i, ss[0][i].text, roles.got[i], wanted[i])
				}
			}
		}
	}
}

type cancelAfterInitialCheck struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *cancelAfterInitialCheck) Err() error {
	err := c.Context.Err()
	c.checks++
	if c.checks == 1 {
		c.cancel()
	}
	return err
}

func TestCancelledScanResultIsNotUsed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &cancelAfterInitialCheck{Context: ctx, cancel: cancel}
	m := &fakeModel{}
	r, err := Import(c, m, "strategy(\"T\")\nstrategy.order(\"L\",strategy.long)")
	if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrUnavailable) || len(r.Problems) != 0 || m.calls != 0 {
		t.Fatal(r, err, m.calls, c.checks)
	}
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	r, err = Import(expired, m, simpleScript)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrUnavailable) || len(r.Problems) != 0 || m.calls != 0 {
		t.Fatal(r, err, m.calls)
	}
}

func TestNoOpTrailingRiskBranch(t *testing.T) {
	chain := bracketBase + shortLock + strings.ReplaceAll(longBracket, "not na(entryAtr)", "strategy.position_size > 0") + strings.ReplaceAll(shortBracket, "if not na(entryAtr)", "else if strategy.position_size < 0")
	for _, tail := range []string{"\nelse\n    x=1\n", "\nelse if close>open\n    x=1\n"} {
		assertLiteralImportedRisk(t, chain+tail)
	}
	for _, call := range []string{
		`strategy.exit("X2","S",stop=AVG+entryAtr*2,limit=AVG-entryAtr*3)`,
		`strategy.close("S")`,
	} {
		assertSourceScan(t, priceAnchors(chain+"\nelse\n    "+call), false)
	}
	shortExit := `strategy.exit("X2","S",stop=AVG+entryAtr*2,limit=AVG-entryAtr*3)`
	for _, tail := range []string{
		"\nelse\n    if close>open\n        " + shortExit,
		"\nelse if close>open\n    x=1\nelse\n    " + shortExit,
	} {
		assertSourceScan(t, priceAnchors(chain+tail), false)
	}
	shortFirst := bracketBase + shortLock + strings.ReplaceAll(shortBracket, "not na(entryAtr)", "strategy.position_size < 0") + "\n" + strings.ReplaceAll(longBracket, "if not na(entryAtr)", "else if strategy.position_size > 0")
	assertLiteralImportedRisk(t, shortFirst+"\nelse\n    x=1")
}
