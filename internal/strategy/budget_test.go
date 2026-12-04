package strategy

import (
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"
)

func cappedDefinition() Definition {
	d := simple()
	d.Params["L"] = float64(MaxIndicatorLength)
	for i := range 64 {
		// 96 leaves give 191 nodes; four indicator replacements add eight,
		// reaching 199 nodes (the largest binary tree below the 200-node cap).
		leaves := make([]Expr, 96)
		for j := range leaves {
			leaves[j] = float64(1)
		}
		for j := range 4 {
			leaves[j] = expr("highest", "low", "L")
		}
		var tree func([]Expr) Expr
		tree = func(xs []Expr) Expr {
			if len(xs) == 1 {
				return xs[0]
			}
			mid := len(xs) / 2
			return expr("+", tree(xs[:mid]), tree(xs[mid:]))
		}
		d.Series = append(d.Series, Series{Name: fmt.Sprintf("sample%d", i), Type: "number", Expr: tree(leaves)})
	}
	return d
}
func TestEvaluationBudget(t *testing.T) {
	d := cappedDefinition()
	validation := Validate(d)
	if !validation.OK() {
		t.Fatal(validation.Error())
	}
	raw, _ := json.Marshal(d)
	bars := makeBars(18000)
	for i := range bars {
		bars[i].Open = 20000
		bars[i].Close = 20000
		bars[i].High = 20001
		bars[i].Low = 20000 - float64(i)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	result, err := Evaluate(d, bars)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(result)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("64 series; 199 nodes/expression; 256 indicators; length=1000; bars=18000; document=%d bytes; elapsed=%s; allocated=%d bytes; race=%v", len(raw), elapsed, allocated, raceEnabled)
	if allocated >= 64*1024*1024 {
		t.Fatalf("allocation budget exceeded: %d bytes", allocated)
	}
	if !raceEnabled && !testing.Short() && elapsed >= 5*time.Second {
		t.Fatalf("evaluation budget exceeded: %s", elapsed)
	}
}

func TestExtremaWorkBound(t *testing.T) {
	const bars = 18000
	for _, op := range []string{"highest", "lowest"} {
		for _, length := range []int{10, 1000} {
			for _, pattern := range []string{"ascending", "descending", "churning", "na_runs"} {
				t.Run(fmt.Sprintf("%s/%d/%s", op, length, pattern), func(t *testing.T) {
					var w window
					for i := range bars {
						x := float64(i)
						switch pattern {
						case "descending":
							x = -x
						case "churning":
							x = float64((i * 337) % 7919)
						case "na_runs":
							if i%1500 >= 250 && i%1500 < 1400 {
								x = math.NaN()
							}
						}
						w.next(x, length, op)
					}
					// Each sample is inserted once and either expires or is popped once;
					// at most one failed head/tail comparison is made per observation.
					const limit = 4 * bars
					if w.comparisons == 0 || w.comparisons > limit {
						t.Fatalf("non-linear extrema work: comparisons=%d limit=%d bars=%d length=%d", w.comparisons, limit, bars, length)
					}
					t.Logf("comparisons=%d limit=%d", w.comparisons, limit)
				})
			}
		}
	}
}
