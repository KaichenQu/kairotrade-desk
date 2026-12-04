package scan

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func round6Candidate(price float64) Candidate {
	return Candidate{Ticker: "TTEK", Input: Input{PreviousClose: price}, Stop: price * .94, Target1: price * 1.12}
}

func assertRound6Text(t *testing.T, line string, c Candidate, unsafe bool) {
	t.Helper()
	for _, field := range []string{"catalyst", "comment_zh"} {
		reply := goodReply()
		reply[field] = line
		got := validComment(reply, c.Ticker, commentPrices(c))
		if unsafe {
			if field == "catalyst" {
				if got == nil || got.Catalyst != "" {
					t.Errorf("price %g catalyst leaked %q: %+v", c.Input.PreviousClose, line, got)
				}
			} else if got != nil {
				t.Errorf("price %g comment leaked %q", c.Input.PreviousClose, line)
			}
		} else if got == nil || field == "catalyst" && got.Catalyst != line || field == "comment_zh" && got.Text != line {
			t.Errorf("price %g filtered %q: %+v", c.Input.PreviousClose, line, got)
		}
	}
	if (filteredCatalyst(line, commentPrices(c)) == nil) != unsafe {
		t.Errorf("price %g stored verdict differs for %q", c.Input.PreviousClose, line)
	}
}

func TestRound6PriceBandConstructions(t *testing.T) {
	financial := map[int]string{8: "捌", 35: "叁拾伍", 180: "壹佰捌拾", 2000: "贰仟", 80: "捌拾", 350: "叁佰伍拾", 1800: "壹仟捌佰", 20000: "贰万"}
	for _, price := range []float64{8, 35, 180, 2000} {
		c := round6Candidate(price)
		for _, inside := range []bool{true, false} {
			value := price
			if !inside {
				value *= 10
			}
			digits := strconv.FormatFloat(value, 'f', -1, 64)
			spaced := strings.Join(strings.Split(digits, ""), " ")
			lines := []string{fmt.Sprintf("PT%s", digits), fmt.Sprintf("GB%s", digits), "iPhone " + digits, digits + " 家", digits + " 天", "EPS " + digits, "Model " + digits, digits + " workers", fmt.Sprintf("%g 万", value/10000), financial[int(value)] + " 家", "FY" + digits, "PT" + spaced}
			for _, line := range lines {
				assertRound6Text(t, line, c, inside && line != "捌 家")
			}
		}
		for _, line := range []string{fmt.Sprintf("%g%%", price), fmt.Sprintf("%g bps", price), fmt.Sprintf("%g 季度", price), fmt.Sprintf("%g years", price), fmt.Sprintf("%g 小时", price), fmt.Sprintf("%d年11月22日 8:35", int(price)), fmt.Sprintf("Nov 8, %04d", int(price)), "8:35"} {
			assertRound6Text(t, line, c, false)
		}
	}
	assertRound6Text(t, "2050", round6Candidate(2000), true)
	assertRound6Text(t, "GB200", round6Candidate(180), true)
}

func TestRound6FactualCorpusAtPrices(t *testing.T) {
	for _, price := range []float64{8, 35, 180, 2000} {
		c := round6Candidate(price)
		passed := 0
		for _, line := range round4FactualLines {
			ok := true
			for _, field := range []string{"catalyst", "comment_zh"} {
				reply := goodReply()
				reply[field] = line
				got := validComment(reply, c.Ticker, commentPrices(c))
				if got == nil || field == "catalyst" && got.Catalyst != line || field == "comment_zh" && got.Text != line {
					ok = false
				}
			}
			if filteredCatalyst(line, commentPrices(c)) == nil {
				ok = false
			}
			if ok {
				passed++
			} else {
				t.Logf("price %g factual line filtered: %q", price, line)
			}
		}
		t.Logf("price %g factual corpus: %d/80", price, passed)
		if passed < 70 {
			t.Fatalf("price %g below 70/80: %d; stop before widening exemptions", price, passed)
		}
	}
}

func TestRound6BandEdgesAndScripts(t *testing.T) {
	assertRound6Text(t, "百分之三十五", round6Candidate(100), false)
	assertRound6Text(t, "百分之35", round6Candidate(35), false)
	c := round6Candidate(35)
	for _, line := range []string{"PT0.02K–0.05K", "PT0.02K–1.1", "PT0.02K–0.00005M", "PT0.002万–0.005万", "PT0.02K-$0.05K", "PT24.675", "EPS 49", "35-350 家", "0.0035 万美元", "PT３５", "PT٣٥", "PT𝟑𝟓", "PT3\u200b5", "PT3 5", "叄拾伍 家", "參拾伍 家", "卅五 家", "看十"} {
		candidate := c
		if line == "看十" || line == "PT0.02K–1.1" {
			candidate = round6Candidate(8)
		}
		assertRound6Text(t, line, candidate, true)
	}
	for _, line := range []string{"PT24.67", "EPS 49.01", "35%", "百分之三十五", "35 个基点", "35 basis points", "35 周期"} {
		// 周期 is not a listed multi-character time unit; 周 stays subject to the band.
		assertRound6Text(t, line, c, line == "35 周期")
	}
	for _, line := range []string{"35 年", "35 月", "35 日", "35 天", "35 周", "35 季", "35 秒"} {
		assertRound6Text(t, line, c, true)
	}
	for _, line := range []string{"35 年度", "35 周边", "February 30", "11月31日", "Nov 35", "Nov 8ish"} {
		assertRound6Text(t, line, c, true)
	}
	missing := Candidate{Ticker: "TTEK", Input: Input{PreviousClose: 35}}
	band := commentPrices(missing)
	if band.low != 26.25 || band.high != 43.75 {
		t.Fatal(band)
	}
	assertRound6Text(t, "PT35", missing, true)
}
