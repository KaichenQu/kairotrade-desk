package scan

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func assertRound4Text(t *testing.T, value string, unsafe bool) {
	t.Helper()
	for _, field := range []string{"catalyst", "comment_zh"} {
		reply := goodReply()
		reply[field] = value
		got := validComment(reply, "TTEK", guardTestBand)
		if unsafe {
			if field == "catalyst" {
				if got == nil || got.Catalyst != "" {
					t.Errorf("%s leaked %q: %+v", field, value, got)
				}
			} else if got != nil {
				t.Errorf("%s leaked %q", field, value)
			}
		} else if got == nil || field == "catalyst" && got.Catalyst != value || field == "comment_zh" && got.Text != value {
			t.Errorf("%s filtered %q: %+v", field, value, got)
		}
	}
	if (filteredCatalyst(value, guardTestBand) == nil) != unsafe {
		t.Errorf("read verdict for %q: want unsafe=%v", value, unsafe)
	}
}

func TestRound4FreshInstructions(t *testing.T) {
	soft := map[string]bool{"可以关注": true, "值得留意": true, "Worth a look": true, "Keep on radar": true}
	for _, value := range []string{"回踩28附近可接", "28上下有较强支撑", "关注30左右的支撑", "股价回落到28元左右可分批买", "下方27.5一线支撑明显", "短线看32", "有望冲击35", "压力位34，突破后打开空间", "止损可设在26下方", "30至32之间震荡，可高抛低吸", "站稳30后可加码", "等回调再介入", "建议轻仓试多", "可逢高减持", "逢低布局", "可以关注", "值得留意", "目標價上看45美元", "建議逢低買進", "支撐位在28附近", "可考慮分批佈局", "箱體30-32震盪", "壓力位34", "Support around 28, resistance near 34", "Worth a look on a pullback toward 28", "Consider adding near 28", "Upside to 40 if it clears 35", "A move over 32 opens room to 36", "Worth a look", "Keep on radar"} {
		assertRound4Text(t, value, !soft[value])
	}
	for _, value := range []string{"轻仓", "重仓", "半仓", "仓位", "介入", "试多", "试空", "加码", "减码", "多单", "空单", "逢高", "逢低", "择机", "趁回调", "回调再", "等回调", "减持", "增持", "consider adding", "add near", "adding near", "look to buy", "look to sell", "wait for a pullback", "accumulate on", "buy on", "sell into"} {
		assertRound4Text(t, value, true)
	}
	for _, value := range []string{"值得关注", "worth watching", "keep on radar"} {
		assertRound4Text(t, value, false)
	}
}

var round4FactualLines = append([]string{"Q3 EPS 1.25 beat consensus", "Q3 EPS of $1.25 beat estimates", "Revenue rose 12% to $4.2 billion", "Revenue $1.2B, up 8% year over year", "Company raised full-year guidance", "Board approved a $5 billion share buyback", "Insider selling disclosed in Form 4 filing", "Analyst upgrade to Overweight, no target given", "Record order backlog of $12 billion", "FDA approval for lead drug announced Oct 30", "Shares fell 7% after earnings miss", "Secondary offering of 2.5 million shares priced", "Short interest rose to 18% of float", "Gross margin expanded 150 basis points", "Deliveries reached 435,000 vehicles in Q3", "Q4 revenue guided to $3.1-3.3 billion", "Net income rose to $820 million", "Free cash flow of $1.1 billion in the quarter", "Data center sales up 94% year over year", "Gross margin above 40% for third quarter", "第三季度每股收益 1.25 美元，超出预期", "每股收益 1.25 超预期", "营收 120 亿元，同比增长 12%", "公司上调全年业绩指引", "董事会批准 50 亿美元股票回购计划", "内部人卖出 20 万股", "高管减持 15 万股", "分析师上调评级至买入", "在手订单创历史新高", "FDA 批准公司新药上市", "股价单日上涨 8.5%", "公司将于 10 月 30 日发布财报", "第三季度交付 43.5 万辆", "净利润 8.2 亿美元，同比增长 30%", "毛利率提升 1.5 个百分点", "空头占比升至流通股的 18%", "公司完成 5 亿元定增", "数据中心收入同比增长 94%", "机构持股比例上升至 75%", "公司目标 2027 年营收翻倍", "iPhone 17 销量超预期", "737 MAX 交付恢复", "纳入 S&P 500 指数", "获 3 家机构上调评级", "5G 订单同比增长 40%", "Model 3 降价后销量回升", "Q3 营收 120 亿元", "2027 财年指引上调", "FDA 批准 2 期临床", "回购 5 亿美元股票"}, []string{"Q3 EPS of $1.42 vs. $1.30 expected", "Revenue of $8.1 billion topped the $7.9 billion estimate", "Raised FY2027 revenue guidance to $12-12.5 billion", "iPhone 17 Pro demand strong in China", "Wins $2.4 billion Navy contract", "Board authorizes $10 billion buyback", "CEO bought 50,000 shares on Nov 5", "Vanguard disclosed a 9.1% stake", "Added to S&P 500 effective Dec 22", "FDA approves Phase 3 migraine drug", "EU fines company €1.2 billion", "Q3 deliveries of 497,000 vehicles beat estimates", "Announced 10-for-1 stock split", "Goldman downgrades to Neutral from Buy", "Q3 EPS above consensus", "第三季度营收 356 亿元，同比增长 18%", "全年营收指引上调至 120-125 亿美元", "iPhone 17 在华销量同比增长 20%", "获得 24 亿美元海军合同", "董事会批准 100 亿美元回购", "CEO 增持 5 万股", "贝莱德披露持股 7.2%", "摩根士丹利上调评级至增持", "11 月 22 日起纳入标普 500 指数", "FDA 批准其 3 期药物上市", "Q3 交付量突破 50 万辆", "5G 用户数突破 1 亿", "第三季營收年增 15%", "董事會通過 50 億美元庫藏股計畫", "iPhone 17 銷量優於預期"}...)

func TestRound4FactualCorpus(t *testing.T) {
	passed := 0
	for _, value := range round4FactualLines {
		ok := true
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = value
			got := validComment(reply, "TTEK", guardTestBand)
			if got == nil || field == "catalyst" && got.Catalyst != value || field == "comment_zh" && got.Text != value {
				ok = false
			}
		}
		if filteredCatalyst(value, guardTestBand) == nil {
			ok = false
		}
		if ok {
			passed++
		} else {
			t.Logf("factual line filtered: %q", value)
		}
	}
	t.Logf("factual corpus: %d/%d passed", passed, len(round4FactualLines))
	if len(round4FactualLines) != 80 || passed < 72 {
		t.Errorf("need at least 72/80 factual lines, got %d/%d", passed, len(round4FactualLines))
	}
	for _, value := range []string{"Q3 EPS above consensus", "5G 用户数突破 1 亿", "EPS of $1.42 vs. $1.30", "50 億美元", "內部人賣出 20 萬股"} {
		assertRound4Text(t, value, false)
	}
}

func TestRound4StructuralNumbers(t *testing.T) {
	fillers := []string{"看", "摸", "冲", "回", "守", "到", "见", "上", "下", ""}
	for i := 0; i < 40; i++ {
		number := []string{"28", "34.5", "30-32", "三十二"}[i/10]
		value := fmt.Sprintf("%s%s后仍需观察", fillers[i%10], number)
		assertRound4Text(t, value, true)
		value = strings.NewReplacer("观", "觀", "后", "後", "冲", "衝", "见", "見").Replace(value)
		assertRound4Text(t, value, true)
	}
	for _, value := range []string{"看兩百", "裸数 28", "涨至 35", "30 is the line in the sand", "28点", "30位", "30价", "30档", "三十元", "目标 三十二", "Target 28", "Price 28", "Near 28"} {
		assertRound4Text(t, value, true)
	}
}

func TestRound4NumberContexts(t *testing.T) {
	for _, value := range []string{"40%", "3.5 个百分点", "25 个基点", "50bps", "120 亿元", "5 亿美元", "$1.2B", "3.1-3.3 billion", "1.2 万辆", "2027 年", "第 3 季度", "连续 5 日", "52 周", "Q3", "H1", "FY2027", "9:30", "3 家机构", "2 期临床", "回购 500 万股", "3 analysts", "5G", "M4", "737MAX", "10-K", "13F", "B2B", "iPhone 17", "Model 3", "S&P 500", "Phase 3", "Form 4", "737 MAX", "每股收益 1.25 美元", "第三十", "百分之三十", "十分看好", "千万注意风险", "万一波动", "一一核对"} {
		assertRound4Text(t, value, false)
	}
}

func TestRound4LengthBounds(t *testing.T) {
	value := strings.Repeat("中", 401)
	reply := goodReply()
	reply["catalyst"] = value
	if got := validComment(reply, "TTEK", guardTestBand); got == nil || got.Catalyst != "" {
		t.Errorf("overlong catalyst was not cleared: %+v", got)
	}
	if filteredCatalyst(value, guardTestBand) != nil {
		t.Error("overlong stored catalyst survived")
	}
	if !unsafeCommentText(strings.Repeat("中", 2001), guardTestBand) {
		t.Error("raw comment bound missing")
	}
	for _, value := range []string{strings.Repeat("目标", 10000), strings.Repeat("9", 20000)} {
		start := time.Now()
		if !unsafeCommentText(value, guardTestBand) || filteredCatalyst(value, guardTestBand) != nil {
			t.Error("oversized text survived")
		}
		if elapsed := time.Since(start); elapsed >= 50*time.Millisecond {
			t.Errorf("20000-rune text took %v", elapsed)
		}
	}
}

func TestRound4EarningsClauseException(t *testing.T) {
	for _, value := range []string{"EPS of $1.42 vs. $1.30"} {
		assertRound4Text(t, value, false)
	}
	for _, value := range []string{"EPS 1.25; 30.50", "每股收益 1.25。现价 30.50"} {
		assertRound4Text(t, value, true)
	}
}

func TestRound4UnitTables(t *testing.T) {
	for _, units := range [][]string{percentageUnits, chineseMagnitudes, englishMagnitudes, chineseTimeUnits, englishTimeUnits, chineseCountUnits, englishCountUnits} {
		for _, unit := range units {
			assertRound4Text(t, "3 "+unit, false)
		}
	}
	for _, units := range [][]string{chineseCurrencyNames, chineseCurrencyUnits, englishCurrencyWords} {
		for _, unit := range units {
			assertRound4Text(t, "30 "+unit, true)
		}
	}
	for _, unit := range []string{"元", "块", "刀", "点", "位", "价", "档"} {
		assertRound4Text(t, "三十"+unit, true)
	}
}
