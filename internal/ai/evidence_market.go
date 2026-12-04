package ai

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

// marketIndexes are the index ETFs and micro futures every market block reads, with the name the model cites.
var marketIndexes = []struct {
	symbol string
	name   core.Bilingual
}{
	{"SPY", core.Copy("标普500 ETF", "S&P 500 ETF")}, {"QQQ", core.Copy("纳指100 ETF", "Nasdaq-100 ETF")}, {"DIA", core.Copy("道指 ETF", "Dow ETF")}, {"IWM", core.Copy("罗素2000 ETF", "Russell 2000 ETF")},
	{"MES=F", core.Copy("微型标普期货", "Micro E-mini S&P 500 futures")}, {"MNQ=F", core.Copy("微型纳指期货", "Micro E-mini Nasdaq-100 futures")}, {"MGC=F", core.Copy("微型黄金期货", "Micro Gold futures")}, {"MCL=F", core.Copy("微型原油期货", "Micro WTI Crude Oil futures")},
}

var weekdayNames = [...]core.Bilingual{
	core.Copy("周日", "Sunday"), core.Copy("周一", "Monday"), core.Copy("周二", "Tuesday"),
	core.Copy("周三", "Wednesday"), core.Copy("周四", "Thursday"), core.Copy("周五", "Friday"), core.Copy("周六", "Saturday"),
}

// sparkStaleAfter separates the current session's 5-minute series from one left over from the last session.
const sparkStaleAfter = 18 * time.Hour

// marketReader is the stored market data the block reads; *market.Service satisfies it and tests pass a fake.
type marketReader interface {
	IntradaySpark(ctx context.Context, ticker string) M
	DailyBars(ctx context.Context, ticker string, count int) []any
}

// marketContext builds the market block. quote is the Yahoo daily quote used for the user's own symbols;
// now is a field so the session tests can fix the clock.
type marketContext struct {
	feed  marketReader
	quote func(context.Context, string) (M, error)
	now   time.Time
}

// collectMarket answers a research without a symbol from the indexes, sectors and the user's watchlist.
func (s *Service) collectMarket(ctx context.Context, input ResearchInput, send func(M)) M {
	lang := core.Language(input.Lang)
	readCtx, cancel := context.WithTimeout(core.WithLanguage(ctx, lang), 10*time.Second)
	defer cancel()
	quote := func(ctx context.Context, ticker string) (M, error) {
		result, err := s.loadDailyQuote(ctx, ticker)
		return result.Value, err
	}
	mc := marketContext{feed: market.New(s.app), quote: quote, now: time.Now()}
	block := mc.block(readCtx, input.Watchlist)
	priced := []string{}
	for _, raw := range block["indexes"].([]any) {
		if row := raw.(M); row["last"] != nil {
			priced = append(priced, row["symbol"].(string))
		}
	}
	if asOf, ok := block["asOf"].(string); ok && len(priced) > 0 {
		clock := asOf[len("2006-01-02 "):]
		send(M{"source": M{"id": "market-snapshot", "label": lang.Text("大盘行情 · ", "Broad market · ") + strings.Join(priced, " ") + " · " + clock, "asOf": block["asOf"]}})
	} else {
		send(M{"warning": lang.Text("大盘行情暂不可用。", "Broad-market data is temporarily unavailable.")})
	}
	if chart := mc.chart(readCtx, priced); chart != nil {
		send(M{"chart": chart})
	}
	data := M{"symbol": nil, "fetchedAt": nowISO(), "market": block}
	data["limitation"] = limitationText(data, lang)
	return data
}

// chart draws the first priced index (SPY first) that has stored daily bars; nil when none does. Provenance asOf is
// the last bar's ISO time, since the block's "2006-01-02 15:04 ET" clock does not parse as a date.
func (c marketContext) chart(ctx context.Context, priced []string) M {
	for _, ticker := range priced {
		if bars := c.feed.DailyBars(ctx, ticker, 90); len(bars) > 0 {
			return BuildAnalysisChart(bars, ticker, "1d", M{"id": "yahoo", "asOf": core.Object(bars[len(bars)-1])["time"], "fetchedAt": nowISO(), "verified": true}, core.ContextLanguage(ctx))
		}
	}
	return nil
}

// block holds the session, the indexes with today's range, sector breadth and the watchlist. asOf is the latest
// fresh 5-minute point, or the latest daily bar when no series is from the current session.
func (c marketContext) block(ctx context.Context, watchlist []string) M {
	lang := core.ContextLanguage(ctx)
	indexes := []any{}
	var latest, latestIntraday, latestSpark time.Time
	for _, index := range marketIndexes {
		row, at, sparkAt := c.quoteRow(ctx, index.symbol)
		row["symbol"], row["name"] = index.symbol, index.name.Text(lang)
		indexes = append(indexes, row)
		if at.After(latest) {
			latest = at
		}
		if row["status"] == "intraday" && at.After(latestIntraday) {
			latestIntraday = at
		}
		if sparkAt.After(latestSpark) {
			latestSpark = sparkAt
		}
	}
	intraday := !latestIntraday.IsZero()
	if intraday {
		latest = latestIntraday
	}
	sectors := c.sectors(ctx, latest)
	block := M{"session": marketSession(c.now, lang), "asOf": nil, "note": nil, "indexes": indexes, "sectors": sectors}
	if !latest.IsZero() {
		block["asOf"] = etClock(latest)
	}
	note := ""
	switch {
	case latest.IsZero():
		note = lang.Text("大盘快照暂不可用。", "Broad-market data is temporarily unavailable.")
	case !intraday && !latestSpark.IsZero():
		note = fmt.Sprintf(lang.Text("5 分钟快照停在 %s，不是当前交易时段；有日线的品种改用最近一根日线。", "The 5-minute series last updated at %s. Where available, the latest daily bar is shown."), etClock(latestSpark))
	case !intraday:
		note = lang.Text("没有 5 分钟快照；有日线的品种改用最近一根日线。", "Showing the latest daily bars where available. No 5-minute bars were available.")
	}
	if excluded := len(sectors["excluded"].([]any)); excluded > 0 {
		note += fmt.Sprintf(lang.Text("%d 个板块 ETF 的行情不在 asOf 的交易日，未参与强弱排名，日期见 sectors.excluded。", " %d sector ETFs were excluded from the ranking because their quotes are from another session."), excluded)
	}
	if note != "" {
		block["note"] = note
	}
	if len(watchlist) > 0 {
		rows := make([]any, len(watchlist))
		var wg sync.WaitGroup
		for i, symbol := range watchlist {
			wg.Go(func() { rows[i] = c.watchRow(ctx, symbol) })
		}
		wg.Wait()
		block["watchlist"] = rows
	}
	return block
}

// sectors ranks the sector ETFs whose row is from the same ET trading day as session by change, and keeps the three
// strongest and the three weakest (weakest first). Rows from another day (a stale spark, an older daily bar) are
// listed under excluded instead, since their change belongs to a different session.
func (c marketContext) sectors(ctx context.Context, session time.Time) M {
	ranked, excluded := []M{}, []any{}
	for _, sector := range market.SectorETFs(core.ContextLanguage(ctx)) {
		row, at, _ := c.quoteRow(ctx, sector[0])
		if row["changePct"] == nil {
			continue
		}
		entry := M{"symbol": sector[0], "name": sector[1], "changePct": row["changePct"], "status": row["status"], "asOf": row["asOf"]}
		if etDay(at) != etDay(session) {
			excluded = append(excluded, entry)
			continue
		}
		ranked = append(ranked, entry)
	}
	slices.SortStableFunc(ranked, func(a, b M) int { return cmp.Compare(b["changePct"].(float64), a["changePct"].(float64)) })
	leaders, laggards := []any{}, []any{}
	for i := range min(3, len(ranked)) {
		leaders = append(leaders, ranked[i])
		laggards = append(laggards, ranked[len(ranked)-1-i])
	}
	return M{"available": len(ranked), "leaders": leaders, "laggards": laggards, "excluded": excluded}
}

// quoteRow reads one ticker: the current 5-minute series, else the last stored daily bar, else the stale series.
// It returns the row, the time the row is as of, and the time of the 5-minute series (zero when none is stored).
func (c marketContext) quoteRow(ctx context.Context, ticker string) (M, time.Time, time.Time) {
	series := c.feed.IntradaySpark(ctx, ticker)
	spark, sparkAt := sparkRow(series)
	if spark != nil && !boolean(series["stale"]) && c.now.Sub(sparkAt) < sparkStaleAfter {
		spark["status"] = "intraday"
		return spark, sparkAt, sparkAt
	}
	if bars := c.feed.DailyBars(ctx, ticker, 2); len(bars) > 0 {
		row, at := dailyRow(bars)
		row["status"] = "daily"
		return row, at, sparkAt
	}
	if spark != nil {
		spark["status"] = "stale"
		return spark, sparkAt, sparkAt
	}
	return M{"status": "unavailable"}, time.Time{}, time.Time{}
}

// watchRow reads one of the user's symbols from the Yahoo daily quote, else the stored daily bars. A non-positive
// price is not a quote. The 3-month chart meta often lacks previousClose; the last daily close from a day before
// the quote's own ET day stands in, so a series that lags the quote is not measured from two sessions back.
func (c marketContext) watchRow(ctx context.Context, symbol string) M {
	ticker := market.YahooTicker("", symbol)
	if quote, err := c.quote(ctx, ticker); err == nil {
		if price, ok := numeric(quote["price"]); ok && price > 0 {
			previous, _ := numeric(quote["previousClose"])
			if quoted, err := time.Parse(time.RFC3339, core.String(quote["asOf"])); previous <= 0 && err == nil {
				bars := core.Array(quote["bars"])
				for i := len(bars) - 1; i >= 0; i-- {
					bar := core.Object(bars[i])
					if at, err := time.Parse(time.RFC3339, core.String(bar["time"])); err == nil && etDay(at) < etDay(quoted) {
						previous, _ = numeric(bar["close"])
						break
					}
				}
			}
			status := "quote"
			if quote["status"] == "daily" {
				status = "daily"
			} else if boolean(quote["stale"]) {
				status = "stale"
			}
			return M{"symbol": symbol, "previousClose": positive(previous), "last": price, "changePct": change(previous, price), "asOf": quote["asOf"], "status": status}
		}
	}
	if bars := c.feed.DailyBars(ctx, ticker, 2); len(bars) > 0 {
		if row, _ := dailyRow(bars); row["last"].(float64) > 0 {
			return M{"symbol": symbol, "previousClose": row["previousClose"], "last": row["last"], "changePct": row["changePct"], "asOf": row["asOf"], "status": "daily"}
		}
	}
	return M{"symbol": symbol, "status": "unavailable"}
}

// sparkRow uses OHLC only when every priced point carries it; otherwise it reports the observed close range.
func sparkRow(series M) (M, time.Time) {
	stamps, closes := core.Array(series["timestamp"]), core.Array(series["close"])
	opens, highs, lows := core.Array(series["open"]), core.Array(series["high"]), core.Array(series["low"])
	var firstClose, maxClose, minClose, open, high, low, last, at float64
	allOHLC := true
	for i := range closes {
		price, ok := numeric(closes[i])
		stamp, stamped := numeric(indexed(stamps, i))
		if !ok || !stamped || price <= 0 {
			continue
		}
		if firstClose == 0 {
			firstClose, maxClose, minClose = price, price, price
		}
		maxClose, minClose, last, at = max(maxClose, price), min(minClose, price), price, stamp
		o, validOpen := numeric(indexed(opens, i))
		h, validHigh := numeric(indexed(highs, i))
		l, validLow := numeric(indexed(lows, i))
		if !validOpen || !validHigh || !validLow || o <= 0 || l <= 0 || h < max(o, price) || l > min(o, price) {
			allOHLC = false
			continue
		}
		if open == 0 {
			open, high, low = o, h, l
		} else {
			high, low = max(high, h), min(low, l)
		}
	}
	if firstClose == 0 {
		return nil, time.Time{}
	}
	previous, _ := numeric(series["previousClose"])
	row := M{"previousClose": positive(previous), "last": last, "changePct": change(previous, last), "asOf": isoSeconds(at)}
	if allOHLC {
		row["open"], row["high"], row["low"] = open, high, low
	} else {
		row["rangeBasis"], row["firstClose"], row["maxClose"], row["minClose"] = "close", firstClose, maxClose, minClose
	}
	return row, time.Unix(int64(at), 0)
}

// dailyRow reads the last stored daily bar, with the bar before it as the previous close.
func dailyRow(bars []any) (M, time.Time) {
	bar := core.Object(bars[len(bars)-1])
	previous := 0.0
	if len(bars) > 1 {
		previous, _ = numeric(core.Object(bars[len(bars)-2])["close"])
	}
	open, _ := numeric(bar["open"])
	high, _ := numeric(bar["high"])
	low, _ := numeric(bar["low"])
	last, _ := numeric(bar["close"])
	at, _ := time.Parse(time.RFC3339, core.String(bar["time"]))
	return priceRow(previous, open, high, low, last, bar["time"]), at
}

func priceRow(previous, open, high, low, last float64, asOf any) M {
	return M{"previousClose": positive(previous), "open": open, "high": high, "low": low, "last": last, "changePct": change(previous, last), "asOf": asOf}
}

func positive(value float64) any {
	if value > 0 {
		return value
	}
	return nil
}

// change is the percent move from previous to last, two decimals; nil without a previous close.
func change(previous, last float64) any {
	if previous <= 0 {
		return nil
	}
	return math.Round((last/previous-1)*10000) / 100
}

func etClock(t time.Time) string { return t.In(chartNewYork).Format("2006-01-02 15:04") + " ET" }

func etDay(t time.Time) string { return t.In(chartNewYork).Format("2006-01-02") }

// marketSession classifies now for US equities (盘前 04:00, 盘中 09:30–16:00, 盘后 to 20:00 ET) and CME futures
// (Sun 18:00 – Fri 17:00 ET with the 17:00–18:00 daily break), with the next open while either is not trading.
// shortcut: exchange holidays are not modelled; on a holiday the stale-spark note is what tells the model.
func marketSession(now time.Time, lang core.Language) M {
	et := now.In(chartNewYork)
	at := func(days, hour, minute int) time.Time {
		return time.Date(et.Year(), et.Month(), et.Day()+days, hour, minute, 0, 0, chartNewYork)
	}
	minutes, weekday := et.Hour()*60+et.Minute(), et.Weekday()
	weekend := weekday == time.Saturday || weekday == time.Sunday
	regular := lang.Text("盘中", "Regular session")
	us, usNext := lang.Text("休市", "Closed"), any(nil)
	switch {
	case weekend:
	case minutes >= 9*60+30 && minutes < 16*60:
		us = regular
	case minutes >= 4*60 && minutes < 9*60+30:
		us = lang.Text("盘前", "Premarket")
	case minutes >= 16*60 && minutes < 20*60:
		us = lang.Text("盘后", "After hours")
	}
	if us != regular {
		for days := 0; usNext == nil; days++ {
			if open := at(days, 9, 30); open.After(et) && open.Weekday() != time.Saturday && open.Weekday() != time.Sunday {
				usNext = etClock(open)
			}
		}
	}
	futures, futuresNext := lang.Text("交易中", "Trading"), any(nil)
	switch {
	case weekday == time.Saturday || weekday == time.Sunday && minutes < 18*60 || weekday == time.Friday && minutes >= 17*60:
		futures, futuresNext = lang.Text("休市", "Closed"), etClock(at((7-int(weekday))%7, 18, 0))
	case minutes >= 17*60 && minutes < 18*60:
		futures, futuresNext = lang.Text("日内休市", "Daily break"), etClock(at(0, 18, 0))
	}
	return M{"now": etClock(now), "weekday": weekdayNames[weekday].Text(lang), "us": us, "usNextOpen": usNext, "futures": futures, "futuresNextOpen": futuresNext}
}
