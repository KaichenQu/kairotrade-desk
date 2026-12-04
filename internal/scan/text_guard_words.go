package scan

import (
	"regexp"
	"strings"
)

var chineseTradeWords = []string{"买入", "买进", "卖出", "抄底", "做多", "做空", "吸纳", "入场", "进场", "离场", "出场", "止损", "止盈", "下单", "挂单", "上车", "下车", "梭哈", "低吸", "高抛", "拿住", "埋伏", "潜伏", "跟进", "追高", "追涨", "杀跌", "割肉", "落袋", "买", "卖"}
var advicePrefixes = []string{"建议", "应该", "应当", "可以", "立即", "马上", "直接", "逢低", "逢高", "择机", "可考虑", "推荐", "值得", "适合", "继续", "应", "宜"}
var directAdvicePrefixes = []string{"不", "还不", "快", "赶紧", "该", "要", "别", "勿", "值得", "适合", "可考虑", "建议", "推荐"}
var chineseCompounds = []string{"买方", "卖方", "买盘", "卖盘", "卖压", "买家", "卖家", "购买", "回购", "收购", "买断", "拍卖", "售卖", "出售", "抛售"}
var thirdPartySubjects = []string{"内部人", "高管", "股东", "机构", "基金", "获利盘", "公司", "CEO", "CFO", "董事会"}
var thirdPartyModifiers = []string{"已", "曾", "正", "在", "将", "已经", "正在", "继续", "持续", "近期", "昨日", "今日", "上周", "本周", "连续", "大量", "大幅", "集中", "少量", "净", "计划", "拟", "宣布", "披露", "公告", "报告", "决定", "考虑"}
var englishTradeWords = []string{"buying", "buy", "selling", "sell", "purchase", "accumulate", "add to position", "go long", "go short", "long above", "short below", "take profit", "stop loss", "entry", "exit", "place an order", "place order", "order", "load up", "scale in", "scale out", "trim", "add on dips", "buy the dip", "take a position", "open a position", "close the position", "hold through", "hold until", "get in", "get out", "cut losses", "lock in gains", "consider adding", "add near", "adding near", "look to buy", "look to sell", "wait for a pullback", "accumulate on", "buy on", "sell into"}
var englishNewsWords = []string{"sell-side", "buy-side", "buy-back", "buyback", "insider selling", "selling pressure", "short interest", "order backlog"}
var ratingWords = []string{"评级", "上调至", "下调至", "维持", "首次覆盖", "rating", "upgrade", "downgrade", "initiates", "reiterates", "to Buy", "to Sell", "to Hold", "overweight", "underweight", "upgraded", "downgraded", "initiated", "reiterated", "upgrades", "downgrades", "ratings"}
var ratingLabels = []string{"买入", "卖出", "持有", "增持", "减持", "buy", "sell", "hold"}
var earningsWords = []string{"EPS", "每股收益", "每股盈利"}
var singletonInstructions = []string{"持有", "布局", "hold", "目标价"}

var chinesePositionWords = []string{"仓", "介入", "试多", "试空", "加码", "减码", "多单", "空单", "逢高", "逢低", "择机", "趁回调", "回调再", "等回调", "减持", "增持"}

func wordAlternatives(words []string) string {
	parts := make([]string, len(words))
	for i, word := range words {
		parts[i] = regexp.QuoteMeta(compactComment(word))
	}
	return "(?:" + strings.Join(parts, "|") + ")"
}
func compileWords(words []string) *regexp.Regexp {
	pattern := regexp.MustCompile("(?i)" + wordAlternatives(words))
	pattern.Longest()
	return pattern
}

var chineseTradeRule = compileWords(chineseTradeWords)
var chineseCompoundRule = compileWords(chineseCompounds)
var chinesePositionRule = compileWords(chinesePositionWords)
var thirdPartyClauseRule = compileWords(thirdPartySubjects)
var chineseAdviceTargets = append(append([]string{"持有", "布局"}, chineseTradeWords...), chinesePositionWords...)
var chineseAdviceRule = regexp.MustCompile(wordAlternatives(advicePrefixes) + `[^。；;!?！？]*` + wordAlternatives(chineseAdviceTargets))
var directAdviceRule = regexp.MustCompile(wordAlternatives(directAdvicePrefixes) + `[买卖入抛追]`)
var thirdPartyRule = regexp.MustCompile(wordAlternatives(thirdPartySubjects) + wordAlternatives(thirdPartyModifiers) + `*$`)
var englishTradeRule = compileWords(englishTradeWords)
var englishNewsRule = compileWords(englishNewsWords)
var ratingRule = compileWords(ratingWords)
var ratingLabelRule = compileWords(ratingLabels)
var earningsRule = compileWords(earningsWords)

var ratingSuffixRule = regexp.MustCompile(`(?i)^(?:rating\b|评级)`)
