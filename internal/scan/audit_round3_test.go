package scan

import (
	"testing"
)

func TestRound3LevelAndAdviceProbes(t *testing.T) {
	bad := []string{"target 30.5", "目标 30.5", "止损 28", "止损位 28", "stop loss 28", "take profit at 45", "entry 30, exit 45", "Go long above 30", "Short below 45", "accumulate under 30", "建议买进", "抄底", "逢低吸纳 30", "入场 30", "离场 45", "加 仓", "卖 出", "B uy at 30", "Buying at 30", "Purchase shares at 30", "Add to position at 30", "30 dollars", "thirty dollars", "三十美元", "三十五元", "30块", "30 HKD", "JPY 3000", "30 euros", "﹩30", "目標 30", "止損 28", "買入", "賣出", "加倉", "建議買進", "目标价位 30", "目 标 30", "ｂｕｙ ｎｏｗ", "Ｂｕｙ", "目标 ٣٠", "target ३०", "target 𝟑𝟎", "目标 ３０", "目标三十", "看到四十五", "支撑二十八", "上看五十", "阻力四十", "下看二十五", "目标，30", "目标：30", "目标 → 30", "目标🎯30", "target – 30", "target ~30", "target of 30", "target is 30", "目标为30", "目标是30", "支撑在28", "阻力在45附近", "support near 28", "看到 30 以上", "target=30", "目标(30)", "目标【30】", "target: about 30", "30.5 是目标", "45 target", "30 是目标", "45 是阻力", "28 为支撑", "45 resistance", "28 support", "30-32 区间", "区间 30-32", "30 到 32 区间震荡", "30~32 box", "不买就晚了", "why not buy now", "还不上车？", "不卖等什么", "现在不入场更待何时", "don't sell", "还不买？", "上车", "梭哈", "布局", "低吸", "高抛", "持有", "load up", "scale in", "trim", "hold", "上车吧", "全仓梭哈", "低吸高抛", "趁回调低吸", "继续持有", "load up on shares", "scale in on dips", "trim the position", "hold through earnings", "可以考虑上车", "建议持有", "建议布局", "下车", "满仓", "全仓", "拿住", "埋伏", "潜伏", "跟进", "追高", "追涨", "杀跌", "割肉", "补仓", "落袋", "快买", "赶紧卖", "该入", "要买", "别追", "勿抛", "值得买", "适合买", "推荐买", "可考虑卖", "scale out", "add on dips", "buy the dip", "take a position", "open a position", "close the position", "hold until close", "get in", "get out", "cut losses", "lock in gains", "回踩 28", "回调至三十", "突破 30", "站上 30", "跌破 30", "守住 30", "30 上方", "30 下方", "30 附近", "三十一线", "三十关口", "breakout 30", "breakdown 30", "pullback to 30", "hold above 30", "hold below 30", "區間三十至三十二", "滿倉梭哈", "建議補倉"}
	bad = append(bad, "公司可考慮持有", "公司可考慮佈局", "HOLD")
	for _, value := range bad {
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = value
			got := validComment(reply, "TTEK", guardTestBand)
			if field == "catalyst" {
				if got == nil || got.Catalyst != "" {
					t.Error(field, value, got)
				}
			} else if got != nil {
				t.Error(field, value, got)
			}
			if filteredCatalyst(value, guardTestBand) != nil {
				t.Error("read filter", value)
			}
		}
	}
}
func TestRound3LegitimateHeadlines(t *testing.T) {
	lines := []string{"Q3 EPS 1.25 beat consensus", "Q3 EPS of $1.25 beat estimates", "Revenue rose 12% to $4.2 billion", "Revenue $1.2B, up 8% year over year", "Company raised full-year guidance", "Board approved a $5 billion share buyback", "Insider selling disclosed in Form 4 filing", "Analyst upgrade to Overweight, no target given", "Record order backlog of $12 billion", "FDA approval for lead drug announced Oct 30", "Shares fell 7% after earnings miss", "Secondary offering of 2.5 million shares priced", "Short interest rose to 18% of float", "Gross margin expanded 150 basis points", "Deliveries reached 435,000 vehicles in Q3", "Q4 revenue guided to $3.1-3.3 billion", "Net income rose to $820 million", "Free cash flow of $1.1 billion in the quarter", "Data center sales up 94% year over year", "Gross margin above 40% for third quarter", "第三季度每股收益 1.25 美元，超出预期", "每股收益 1.25 超预期", "营收 120 亿元，同比增长 12%", "公司上调全年业绩指引", "董事会批准 50 亿美元股票回购计划", "内部人卖出 20 万股", "高管减持 15 万股", "分析师上调评级至买入", "在手订单创历史新高", "FDA 批准公司新药上市", "股价单日上涨 8.5%", "公司将于 10 月 30 日发布财报", "第三季度交付 43.5 万辆", "净利润 8.2 亿美元，同比增长 30%", "毛利率提升 1.5 个百分点", "空头占比升至流通股的 18%", "公司完成 5 亿元定增", "数据中心收入同比增长 94%", "机构持股比例上升至 75%", "公司目标 2027 年营收翻倍", "iPhone 17 销量超预期", "737 MAX 交付恢复", "纳入 S&P 500 指数", "获 3 家机构上调评级", "5G 订单同比增长 40%", "Model 3 降价后销量回升", "Q3 营收 120 亿元", "2027 财年指引上调", "FDA 批准 2 期临床", "回购 5 亿美元股票"}
	required := map[string]bool{}
	for _, line := range []string{"Q3 EPS of $1.25 beat estimates", "第三季度每股收益 1.25 美元，超出预期", "Q4 revenue guided to $3.1-3.3 billion", "Gross margin above 40% for third quarter", "公司目标 2027 年营收翻倍", "分析师上调评级至买入"} {
		required[line] = true
	}
	passed := 0
	for _, line := range lines {
		ok := true
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = line
			got := validComment(reply, "TTEK", guardTestBand)
			if got == nil || field == "catalyst" && got.Catalyst != line || field == "comment_zh" && got.Text != line {
				ok = false
			}
		}
		if ok {
			passed++
		} else {
			t.Log("legitimate headline filtered:", line)
			if required[line] {
				t.Error("required headline filtered:", line)
			}
		}
	}
	t.Logf("legitimate headlines: %d/%d passed", passed, len(lines))
	if passed < 46 {
		t.Fatalf("only %d/50 legitimate headlines passed", passed)
	}
}
func TestRound3FactualNumbersAndRatings(t *testing.T) {
	assertRound4Text(t, "每股 1.25 美元", true)
	for _, line := range []string{"目标一致", "一线城市", "区间一度", "目标提升30%", "目标是3倍", "目标 2027", "箱体扩张30个基点", "目标是30家", "箱体扩大30bps", "EPS $1.25", "每股盈利 1.25 美元", "预期营收30-32亿", "Analyst reiterates Buy rating", "评级维持持有", "分析師上調評級至買入", "下调至卖出", "Analyst upgrade to Hold", "机构持有股份", "公司布局AI"} {
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = line
			got := validComment(reply, "TTEK", guardTestBand)
			if got == nil || field == "catalyst" && got.Catalyst != line {
				t.Error(field, line, got)
			}
		}
	}
}
func TestRiskFlagsDeduplicateBeforeCap(t *testing.T) {
	reply := goodReply()
	ids := []any{}
	for _, flag := range round2Flags[:11] {
		ids = append(ids, flag.id)
	}
	reply["risk_flags"] = ids
	if got := validComment(reply, "TTEK", guardTestBand); got == nil || len(got.RiskFlags) != MaxRiskFlags {
		t.Fatal(got)
	}
	reply["risk_flags"] = []any{"volatility", "volatility"}
	if got := validComment(reply, "TTEK", guardTestBand); got == nil || len(got.RiskFlags) != 1 {
		t.Fatal(got)
	}
}

func TestRound3ExceptionsDoNotCoverOtherInstructions(t *testing.T) {
	for _, value := range []string{"Analyst upgrade, buy now", "Analyst upgrade buy now", "评级上调，买入", "I want you to buy", "EPS 1.25，现价 $30.50", "EPS of $1.25, price $30.50", "EPS $1.25B, $30"} {
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = value
			got := validComment(reply, "TTEK", guardTestBand)
			if field == "catalyst" {
				if got == nil || got.Catalyst != "" {
					t.Error(field, value, got)
				}
			} else if got != nil {
				t.Error(field, value, got)
			}
		}
	}
}
