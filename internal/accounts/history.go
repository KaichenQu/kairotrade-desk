package accounts

import (
	"context"
	"fmt"
	"strings"

	"kairotrade/internal/core"
)

func (s *Service) historyBlock(ctx context.Context, uid, symbol string) (string, error) {
	if uid == "" || symbol == "" || !s.enabled() {
		return "", nil
	}
	base := normalizeSymbol(symbol)
	if base == "" {
		return "", nil
	}
	lang := core.ContextLanguage(ctx)
	v, e := s.rpc(ctx, "get_recent_notes", map[string]any{"uid": uid, "sym": base, "lim": 6})
	rows := core.Array(v)
	if e == nil && len(rows) > 0 {
		lines := []string{}
		longs, shorts := 0, 0
		for _, x := range rows {
			r := core.Object(x)
			parts := []string{}
			for _, k := range []string{"note_date", "direction"} {
				if str(r[k]) != "" {
					parts = append(parts, str(r[k]))
				}
			}
			for _, pair := range [][2]string{{"entry_price", "@"}, {"stop_loss", "SL "}, {"take_profit", "TP "}, {"risk_reward", "R:R "}, {"confidence", "conf "}} {
				if r[pair[0]] != nil {
					parts = append(parts, pair[1]+str(r[pair[0]]))
				}
			}
			if o := str(r["outcome"]); o != "" && o != "unknown" {
				parts = append(parts, "→ "+o)
			}
			if a := str(r["analysis_type"]); a != "" && a != "unknown" {
				parts = append(parts, "["+a+"]")
			}
			if r["direction"] == "long" {
				longs++
			}
			if r["direction"] == "short" {
				shorts++
			}
			lines = append(lines, "- "+strings.Join(parts, "  "))
		}
		tally := ""
		if longs+shorts > 0 {
			tally = fmt.Sprintf(lang.Text(
				"\n\n近 %d 笔方向分布:做多 %d / 做空 %d(历史参考,本图请独立判断 AI 方向)。",
				"\n\nDirection in the last %d trades: %d long, %d short. Use this history as context and assess the current chart independently.",
			), len(rows), longs, shorts)
		}
		return fmt.Sprintf(lang.Text(
			"# 你过去在 %s 上的交易记录(最近 %d 笔,来自你的交易笔记)\n\n分析当前这张图时,参考这些历史:你在这个品种上偏多还是偏空?哪些 setup 成了/败了?有没有重复犯的错?\n\n%s%s",
			"# Your trading history for %s (last %d entries from your trade notes)\n\nUse the history as context for the current chart. Did you tend to go long or short? Which setups worked or failed? Did any mistakes recur?\n\n%s%s",
		), base, len(lines), strings.Join(lines, "\n"), tally), nil
	}
	owner, err := s.resolveOwnerID(ctx)
	if err != nil {
		return "", nil
	}
	v, e = s.rpc(ctx, "get_symbol_aggregate", map[string]any{"uid": owner, "sym": base})
	agg := first(v)
	if e != nil || core.Number(agg["total"]) == 0 {
		return "", nil
	}
	outcomes := ""
	if core.Number(agg["wins"])+core.Number(agg["losses"]) > 0 {
		outcomes = fmt.Sprintf(lang.Text(",已了结部分胜 %v / 负 %v", ", with %v wins and %v losses among closed trades"), agg["wins"], agg["losses"])
	}
	return fmt.Sprintf(lang.Text(
		"# 社区历史参考(%s,聚合统计)\n\n你还没有自己的交易笔记。以下是平台历史交易在 %s 上的整体分布(仅统计,不含具体点位):共 %v 笔,做多 %v / 做空 %v%s。仅作背景参考,本图方向请独立判断。",
		"# Community trading history (%s, aggregate)\n\nYou have no trade notes yet. The aggregate for %s covers %v trades: %v long and %v short%s. Use this history as context and assess the current chart independently.",
	), base, base, agg["total"], agg["longs"], agg["shorts"], outcomes), nil
}
