package market

import (
	"context"
	"maps"
	"net/http"
	"sort"
	"time"

	"kairotrade/internal/core"
)

type sourceMeta struct {
	group string
	label core.Bilingual
}

// Keyed by row id: the provider kind, or spark-intraday for the batch spark provider.
var dataSourceMeta = map[string]sourceMeta{
	kindQuote:        {"market", core.Copy("报价", "Quotes")},
	"spark-intraday": {"market", core.Copy("日内走势", "Intraday sparklines")},
	kindSpark:        {"market", core.Copy("走势缩略图", "Sparklines")},
	"ohlcv-series":   {"market", core.Copy("K 线历史", "Historical bars")},
	kindBars:         {"market", core.Copy("K 线", "Price bars")},
	kindNews:         {"news", core.Copy("新闻快讯", "News")},
	kindCOT:          {"official", core.Copy("期货持仓报告", "Futures positioning report")},
	kindCalendar:     {"official", core.Copy("经济日历", "Economic calendar")},
	kindMacro:        {"official", core.Copy("宏观数据", "Economic data")},
	kindSECTickers:   {"disclosures", core.Copy("上市公司代码目录", "Listed company directory")},
	kindSECFilings:   {"disclosures", core.Copy("公司申报文件", "Company filings")},
	kindSECForm4:     {"disclosures", core.Copy("内部人申报", "Insider filings")},
	kindAnalyst:      {"market", core.Copy("分析师评级", "Analyst recommendations")},
}

// Labels by agent source id, shared by the source inventory and Agent Watch headers.
var agentSourceLabels = map[string]core.Bilingual{
	"kalshi-fed":     core.Copy("联储决议预测", "Fed decision odds"),
	"kalshi-cpi":     core.Copy("CPI 环比预测", "CPI m/m odds"),
	"polymarket-fed": core.Copy("利率路径预测", "Rate path odds"),
	"quiver-ai":      core.Copy("AI 策略组合", "AI strategy portfolios"),
	"stocktwits":     core.Copy("社区热门标的", "Community trending"),
	"ai4trade":       core.Copy("AI 交易排行", "AI trading leaderboard"),
}

// News keeps the upstream fetchedAt in epoch milliseconds; every other snapshot stores an ISO string.
func fetchedTime(v any) time.Time {
	if ms, ok := v.(float64); ok {
		return time.UnixMilli(int64(ms))
	}
	return parseISO(v)
}

func (s *Service) dataSources(w http.ResponseWriter, r *http.Request) {
	// Status is the same for everyone and costs a Redis read per provider id, so one minute is shared.
	cached, err := core.Remember(r.Context(), s.app.Cache, "public:data-sources:v2", core.CacheOptions{TTL: 60 * time.Second}, func(ctx context.Context) ([]M, error) { return s.dataSourceRows(ctx), nil })
	rows := cached.Value
	if err != nil {
		rows = s.dataSourceRows(r.Context())
	}
	lang := core.RequestLanguage(r)
	localized := make([]M, 0, len(rows))
	for _, row := range rows {
		copy := maps.Clone(row)
		delete(copy, "sourceUrl")
		copy["label"] = lang.Text(str(row["label"]), str(row["labelEn"]))
		localized = append(localized, copy)
	}
	w.Header().Add("Vary", "Accept-Language")
	w.Header().Set("Cache-Control", "public, max-age=60")
	core.JSON(w, 200, M{"sources": localized})
}

func (s *Service) dataSourceRows(ctx context.Context) []M {
	now := s.now()
	rows := []M{}
	add := func(id string, meta sourceMeta, cadence time.Duration, at time.Time, enabled, stale bool) {
		row := M{"id": id, "group": meta.group, "label": meta.label.Text(core.Chinese), "labelEn": meta.label.Text(core.English), "cadenceSeconds": int(cadence.Seconds()), "updatedAt": nil, "stale": enabled && stale, "enabled": enabled}
		if !at.IsZero() {
			row["updatedAt"] = iso(at)
		}
		rows = append(rows, row)
	}
	// Public and disclosure rows are stale with no snapshot or when the newest is older than twice the cadence.
	for _, p := range s.publicProviders() {
		id := p.Kind()
		if _, ok := p.(batchProvider); ok {
			id = "spark-intraday"
		}
		meta, ok := dataSourceMeta[id]
		if !ok {
			continue
		}
		var ids []string
		// Status uses the complete universe, not the scheduler's bounded, cursor-advancing selection.
		switch p.Kind() {
		case kindSECForm4:
			ids = s.secFilingIDs(ctx)
		case kindAnalyst:
			ids = s.analystSymbols(ctx)
		default:
			ids = p.IDs(ctx)
		}
		cadence := p.Cadence(now)
		var latest time.Time
		for _, item := range ids {
			// cachedMap, not publicSnapshot: TestPublicKindConstantsMatchReaders needs constant kinds at publicSnapshot calls.
			if at := fetchedTime(s.cachedMap(ctx, publicKey(p.Kind(), item))["fetchedAt"]); at.After(latest) {
				latest = at
			}
		}
		add(id, meta, cadence, latest, len(ids) > 0, latest.IsZero() || now.Sub(latest) > 2*cadence)
	}
	var latestSeries time.Time
	for id, entry := range s.seriesIndex(ctx) {
		// 12 h tile entries would mask a stale futures lane.
		if at := parseISO(entry.At); !tileSeries(id) && at.After(latestSeries) {
			latestSeries = at
		}
	}
	add("ohlcv-series", dataSourceMeta["ohlcv-series"], 5*time.Minute, latestSeries, s.sidecar("/history", nil) != "", latestSeries.IsZero() || now.Sub(latestSeries) > 2*seriesCadence("5m", now))
	names := make([]string, 0, len(datasets))
	for dataset := range datasets {
		names = append(names, dataset)
	}
	sort.Strings(names)
	for _, dataset := range names {
		var at time.Time
		if ms := int64(n(s.cachedMap(ctx, dataKey(dataset))["at"])); ms > 0 {
			at = time.UnixMilli(ms)
		}
		cadence := disclosureTTL(dataset)
		add(dataset, sourceMeta{"disclosures", datasets[dataset].label}, cadence, at, true, at.IsZero() || now.Sub(at) > 2*cadence)
	}
	// Agent rows keep agentStale's rule so they agree with /api/agent-watch.
	for _, src := range agentSources {
		label, ok := agentSourceLabels[src.ID]
		if !ok {
			label = core.Copy("市场观察", "Market watch")
		}
		meta := sourceMeta{"agents", label}
		saved, _ := s.agentCached(ctx, src.ID)
		var at time.Time
		if saved != nil {
			at = time.UnixMilli(saved.At)
		}
		add(src.ID, meta, src.Cadence, at, src.Enabled(s), saved == nil || s.agentStale(src, saved))
	}
	return rows
}
