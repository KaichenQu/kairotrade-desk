//go:build !race

package scan

import (
	"strings"
	"testing"
	"time"
)

func TestRound6GuardBoundCost(t *testing.T) {
	value := strings.Repeat("EPS to $1 ", 200)
	start := time.Now()
	_ = unsafeCommentText(value, guardTestBand)
	if elapsed := time.Since(start); elapsed >= 5*time.Millisecond {
		t.Errorf("2000-rune bound took %v", elapsed)
	}
}

func TestRound6GuardActualBoundCost(t *testing.T) {
	for _, size := range []int{400, 2000, 20000} {
		value := strings.Repeat("EPS to $1 ", size/10)
		start := time.Now()
		unsafe := unsafeCommentText(value, guardTestBand)
		elapsed := time.Since(start)
		t.Logf("%d runes guard: %v", size, elapsed)
		limit := 5 * time.Millisecond
		if size == 20000 {
			limit = 50 * time.Millisecond
		}
		if elapsed >= limit {
			t.Errorf("%d runes took %v", size, elapsed)
		}
		if size > 400 && !unsafe {
			t.Error("oversize input survived")
		}
	}
}
