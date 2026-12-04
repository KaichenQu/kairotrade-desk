package scan

import (
	"regexp"
	"strings"
)

var percentageUnits = []string{"%", "个百分点", "个基点", "bps", "basis points"}
var chineseMagnitudes = []string{"百万", "千万", "亿", "万"}
var englishMagnitudes = []string{"million", "billion", "bn", "trillion", "K", "M", "B"}
var chineseTimeUnits = []string{"财年", "季度", "世纪", "小时", "分钟", "秒钟", "年", "月", "日", "天", "周", "季", "秒"}
var englishTimeUnits = []string{"years", "year", "months", "month", "weeks", "week", "days", "day", "quarters", "quarter", "hours", "hour", "minutes", "minute", "seconds", "second"}
var chineseCountUnits = []string{"家", "个", "名", "人", "款", "项", "台", "辆", "架", "艘", "座", "条", "只", "支", "份", "笔", "次", "起", "例", "件", "期", "代", "轮", "批", "倍", "股", "岁", "页", "层", "吨"}
var englishCountUnits = []string{"shares", "share", "units", "unit", "employees", "employee", "stores", "store", "patients", "patient", "customers", "customer", "countries", "country", "states", "state", "sites", "site", "drugs", "drug", "analysts", "analyst", "times", "time", "items", "item", "contracts", "contract", "people", "jobs", "job", "workers", "worker", "colors", "vehicles", "vehicle", "x"}

// Audited against jieba's pinned dictionary; counted objects and durations remain units.
var chineseUnitCollisions = []string{
	"支撑", "支持", "支付", "支出", "周边", "周围", "天花板", "天气", "天然", "只是", "只有", "只要", "只能", "代表", "代理", "代替", "台阶", "台风", "台积电", "起涨", "起伏", "起码", "起来", "位置",
	"家族", "家庭", "个股", "个体", "名义", "名次", "人气", "人口", "款式", "项目", "架构", "座位", "条款", "条件", "份额", "笔记", "次日", "例行", "期货", "期间", "期限", "轮廓", "批评", "倍增", "股价", "股票", "股东", "岁月", "页面", "层面", "吨位", "年轻", "月亮", "日益", "季节", "秒杀", "万一",
}
var englishCountAdjectives = []string{"new", "additional", "more"}
var chineseNumeralExceptions = []string{"十分", "千万", "万一", "一一"}
var numberNamePrefixes = []string{"iPhone", "iPad", "Mac", "Model", "Phase", "Form", "Windows", "Galaxy", "Pixel", "Gen", "Series", "Section", "Rule", "Chapter", "Type", "Version", "Boeing", "Airbus", "S&P", "Nasdaq", "Russell", "Dow", "Fortune", "FTSE", "Nikkei", "标普", "纳斯达克", "纳指", "罗素", "道琼斯", "财富", "沪深", "恒生", "日经"}
var earningsComparisonConnectors = []string{"vs", "vs.", "versus", "from", "to", "compared with", "against", "expected", "estimate", "consensus", "预期", "预估", "市场预期", "一致预期", "去年同期", "上年同期", "上季度", "高于", "低于", "对比", "相比"}
var earningsValueLinks = []string{":", "of", "was", "at", "为", "是", "达", "达到", "约", "的"}
var calendarMonthNames = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December", "Jan", "Feb", "Mar", "Apr", "Jun", "Jul", "Aug", "Sep", "Sept", "Oct", "Nov", "Dec"}
var modelSuffixes = []string{"MAX"}
var chineseCurrencyNames = []string{"美元", "美金", "港元", "日元", "欧元", "人民币"}
var chineseCurrencyUnits = []string{"元", "圆", "块", "刀"}
var englishCurrencyWords = []string{"USD", "HKD", "JPY", "EUR", "GBP", "CNY", "RMB", "dollar", "dollars", "buck", "bucks", "euro", "euros"}

func unitAlternatives(words []string) string {
	parts := make([]string, len(words))
	for i, word := range words {
		parts[i] = strings.ReplaceAll(regexp.QuoteMeta(word), " ", `\s+`)
	}
	return "(?:" + strings.Join(parts, "|") + ")"
}
