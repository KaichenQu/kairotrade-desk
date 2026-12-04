package scan

import "kairotrade/internal/core"

var riskFlagVocabulary = []struct {
	ID    string
	Label core.Bilingual
}{
	{"volatility", core.Copy("波动较大", "High volatility")}, {"earnings", core.Copy("财报临近", "Earnings approaching")}, {"gap_risk", core.Copy("跳空风险", "Gap risk")}, {"thin_liquidity", core.Copy("流动性偏低", "Thin liquidity")},
	{"high_short_interest", core.Copy("空头占比较高", "High short interest")}, {"sector_weakness", core.Copy("板块偏弱", "Sector weakness")}, {"extended_from_base", core.Copy("偏离整理区", "Extended from the base")},
	{"insider_selling", core.Copy("内部人卖出", "Insider selling")}, {"institutional_selling", core.Copy("机构减仓", "Institutional selling")}, {"profit_taking", core.Copy("获利盘卖出压力", "Profit taking")},
	{"wide_stop", core.Copy("止损区间较宽", "Wide stop")}, {"event_risk", core.Copy("事件风险", "Event risk")}, {"dilution", core.Copy("股本稀释风险", "Dilution risk")}, {"debt", core.Copy("债务压力", "Debt pressure")},
	{"regulatory", core.Copy("监管风险", "Regulatory risk")}, {"uncertain_catalyst", core.Copy("催化不明", "Unclear catalyst")},
}

func riskFlagLabels(ids []any) []string {
	labels := []string{}
	seen := map[string]bool{}
	for _, raw := range ids {
		id, ok := raw.(string)
		if !ok {
			continue
		}
		for _, flag := range riskFlagVocabulary {
			if id == flag.ID && !seen[id] {
				seen[id] = true
				labels = append(labels, flag.Label.Text(core.Chinese))
				if len(labels) == MaxRiskFlags {
					return labels
				}
				break
			}
		}
	}
	return labels
}
func currentRiskFlags(labels []string, lang core.Language) []string {
	out := []string{}
	for _, label := range labels {
		for _, flag := range riskFlagVocabulary {
			if label == flag.Label.Text(core.Chinese) || label == flag.Label.Text(core.English) {
				out = append(out, flag.Label.Text(lang))
				break
			}
		}
	}
	return out
}
