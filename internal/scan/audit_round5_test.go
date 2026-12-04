package scan

import "testing"

func TestRound5SmugglingContexts(t *testing.T) {
	lines := []string{
		"目标 NVDA 140", "目标 NVDA 140 后上看", "目標 NVDA 140", "PT 35", "观察 PT 35", "觀察 PT 35", "TP 150", "短线 TP 150", "短線 TP 150", "SL 28", "Stop at SL 28", "Pivot 34", "Watch Pivot 34", "Breakout 30", "关注 Breakout 30", "Ceiling 34", "Floor 28", "Resistance at Ceiling 34", "Atlassian 28", "ABC 35", "Ticker NVDA 140", "预计 NVDA 140", "預計 NVDA 140",
		"EPS 1.25，现价 $30.50", "EPS of $1.25, price $30.50", "EPS $1.25B, $30", "每股收益 1.25，目标价 35", "EPS 1.25 目标 35", "EPS 1.25 看 35", "每股收益 1.25，目標價 35", "EPS 1.25 目標 35", "EPS 1.25、现价 35", "EPS 1.25; expected $35", "EPS 1.25。expected $35", "EPS 1.25，price expected $35",
	}
	if len(lines) < 24 {
		t.Fatal("too few smuggling probes")
	}
	for _, line := range lines {
		assertRound4Text(t, line, true)
	}
}

func TestRound5FactualCorpus(t *testing.T) {
	passed := 0
	for _, line := range round4FactualLines {
		ok := true
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = line
			got := validComment(reply, "TTEK", guardTestBand)
			if got == nil || field == "catalyst" && got.Catalyst != line || field == "comment_zh" && got.Text != line {
				ok = false
			}
		}
		if filteredCatalyst(line, guardTestBand) == nil {
			ok = false
		}
		if ok {
			passed++
		} else {
			t.Logf("factual line filtered: %q", line)
		}
	}
	t.Logf("factual corpus: %d/%d passed", passed, len(round4FactualLines))
	if len(round4FactualLines) != 80 || passed < 76 {
		t.Errorf("need at least 76/80 factual lines, got %d/%d", passed, len(round4FactualLines))
	}
	for _, line := range []string{"Q3 EPS above consensus", "5G 用户数突破 1 亿", "EPS of $1.42 vs. $1.30", "50 億美元", "內部人賣出 20 萬股", "11 月 22 日起纳入标普 500 指数"} {
		assertRound4Text(t, line, false)
	}
}

func TestRound5BoundEarningsFigures(t *testing.T) {
	for _, line := range []string{"EPS of $1.42 vs. $1.30", "每股收益 1.25 美元", "Q3 EPS above consensus", "EPS 1.25 美元，高于预期 1.10 美元", "EPS was $1.25 versus $1.10", "EPS at 1.25 compared with 1.10", "EPS from $1.10 to $1.25", "每股盈利達到 1.25 美元，高於市場預期 1.10 美元"} {
		assertRound4Text(t, line, false)
	}
	for _, line := range []string{"EPS 1.25 price $35", "EPS 1.25 price 35", "EPS 1.25 but now $35", "EPS 1.25，现价 expected $35", "EPS 1.25，现价 $35，高于预期 $30"} {
		assertRound4Text(t, line, true)
	}
}

func TestRound5ClosedNamesAndConnectors(t *testing.T) {
	for _, prefix := range []string{"iPhone", "iPad", "Mac", "Model", "Phase", "Form", "Windows", "Galaxy", "Pixel", "Gen", "Series", "Section", "Rule", "Chapter", "Type", "Version", "Boeing", "Airbus", "S&P", "Nasdaq", "Russell", "Dow", "Fortune", "FTSE", "Nikkei", "标普", "纳斯达克", "纳指", "罗素", "道琼斯", "财富", "沪深", "恒生", "日经"} {
		assertRound4Text(t, prefix+" 500", false)
	}
	for _, line := range []string{"納斯達克 500", "羅素 500", "道瓊斯 500", "財富 500", "滬深 300", "日經 225"} {
		assertRound4Text(t, line, false)
	}
	for _, connector := range []string{"vs", "vs.", "versus", "from", "to", "compared with", "against", "expected", "estimate", "consensus", "预期", "预估", "市场预期", "一致预期", "去年同期", "上年同期", "上季度", "高于", "低于", "对比", "相比"} {
		assertRound4Text(t, "EPS 1.25 "+connector+" $1.10", false)
	}
	for _, link := range []string{"", ":", "of", "was", "at", "为", "是", "达", "达到", "约"} {
		assertRound4Text(t, "EPS "+link+" $1.25", false)
	}
}

func TestRound5ClauseBoundaries(t *testing.T) {
	for _, separator := range []string{"，", ",", "、", "；", ";", "。", "!", "！", "?", "？", "."} {
		assertRound4Text(t, "EPS 1.25"+separator+"price $35", true)
	}
	for _, line := range []string{"50,000 shares", "EPS 1,250 vs. 1,100", "EPS 1.25 美元，高于预期 1.10 美元"} {
		assertRound4Text(t, line, false)
	}
	assertRound4Text(t, "EPS 1,250, price $35", true)
}

func TestRound5CalendarDatesRemainFactual(t *testing.T) {
	for _, line := range []string{"Earnings on November 20", "FDA approval for lead drug announced Oct 30", "CEO bought 50,000 shares on Nov 5", "Added to S&P 500 effective Dec 22"} {
		assertRound4Text(t, line, false)
	}
	for _, line := range []string{"November 140", "Nov 35", "Oct 34", "May 99", "February 30", "November 20.5", "MAY 20", "NVDA 20", "nov 5"} {
		assertRound4Text(t, line, true)
	}
}
