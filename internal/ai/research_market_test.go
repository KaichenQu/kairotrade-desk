package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestInferSymbol(t *testing.T) {
	for question, want := range map[string]string{
		"NVDA 开盘怎么样":   "NVDA",
		"$tsla 今天呢":    "TSLA",
		"看看 $BRK.B":    "BRK.B",
		"MNQ1! 今晚走势":   "MNQ=F",
		"MES 开盘了":      "MES=F",
		"英伟达今天怎么样":     "NVDA",
		"纳指开盘":         "QQQ",
		"英伟达 NVDA 一起看": "NVDA",
		"开盘了 你看看怎么样":   "",
		"CPI 公布后怎么看":   "",
		"纳指和标普谁强":      "",
		"nvda 小写不算":    "",
		// The whole token is the candidate: no prefix of a longer word, no truncated cashtag.
		"NVDAfoo 是什么":                 "",
		"NVDA_x":                      "",
		"APPle earnings":              "",
		"$BRK-B 今天怎么样":                "BRK-B",
		"$ABCDEFGHIJK":                "ABCDEFGHIJK",
		"$ABCDEFGHIJKLMNOPQRSTUVWXYZ": "",
		"NVDA. 还能买吗":                  "NVDA",
		"NASDAQ:NVDA 怎么样":             "NASDAQ:NVDA",
		// Ambiguous English words need a cashtag or an exchange prefix.
		"NOW what is the market doing?": "",
		"COST 太高了":                      "",
		"Will the market OPEN higher?":  "",
		"SOXL 怎么样":                      "SOXL",
		"$NOW 财报":                       "NOW",
		"NYSE:NOW 怎么样":                  "NYSE:NOW",
		// Commodity names count only as the instrument, not inside an everyday compound.
		"黄金时段的大盘表现如何":  "",
		"黄金周 NVDA 怎么样": "NVDA",
		"NVDA 出现黄金交叉":  "NVDA",
		"黄金价格怎么看":      "MGC=F",
		"原油期货今晚":       "MCL=F",
		"看看黄金":         "MGC=F",
		"黄金和原油怎么样":     "",
	} {
		if got, _ := inferSymbol(question); got != want {
			t.Errorf("inferSymbol(%q) = %q, want %q", question, got, want)
		}
	}
}

// ambiguousWords copies AMBIGUOUS_WORDS from web/src/lib/questionSymbols.ts; this keeps the two lists equal.
func TestAmbiguousWordsMatchWeb(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "questionSymbols.ts"))
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`AMBIGUOUS_WORDS = new Set\(\[([^\]]*)\]`).FindSubmatch(source)
	if list == nil {
		t.Fatal("AMBIGUOUS_WORDS not found")
	}
	web := strings.Fields(strings.NewReplacer("'", "", ",", " ").Replace(string(list[1])))
	if len(web) != len(ambiguousWords) {
		t.Fatal(web, ambiguousWords)
	}
	for _, word := range web {
		if !ambiguousWords[word] {
			t.Error("missing", word)
		}
	}
}

// The quote's change is measured from the last daily close before the quote's own session; a non-positive quote
// falls back to the stored bars.
func TestWatchRow(t *testing.T) {
	monday := "2026-10-26T14:34:00.000Z"
	thursday, friday := M{"time": "2026-10-22T13:30:00.000Z", "close": 100.0}, M{"time": "2026-10-23T13:30:00.000Z", "close": 110.0}
	stored := fakeMarket{daily: map[string][]any{"AAPL": {dailyBar("2026-10-22", 99, 101, 98, 100), dailyBar("2026-10-23", 100, 111, 99, 110)}}}
	for name, tc := range map[string]struct {
		quote          M
		feed           fakeMarket
		status         string
		last, previous any
		change         any
	}{
		"daily series lags the quote":     {M{"price": 111.0, "asOf": monday, "bars": []any{thursday, friday}}, fakeMarket{}, "quote", 111.0, 110.0, 0.91},
		"last bar is the quote's session": {M{"price": 111.0, "asOf": monday, "bars": []any{thursday, friday, M{"time": "2026-10-26T13:30:00.000Z", "close": 111.0}}}, fakeMarket{}, "quote", 111.0, 110.0, 0.91},
		"meta previous close wins":        {M{"price": 111.0, "previousClose": 100.0, "asOf": monday, "bars": []any{thursday, friday}}, fakeMarket{}, "quote", 111.0, 100.0, 11.0},
		"no quote time":                   {M{"price": 111.0, "bars": []any{thursday, friday}}, fakeMarket{}, "quote", 111.0, nil, nil},
		"zero price uses the store":       {M{"price": 0.0, "previousClose": 100.0, "asOf": monday}, stored, "daily", 110.0, 100.0, 10.0},
		"negative price uses the store":   {M{"price": -1.0, "previousClose": 100.0, "asOf": monday}, stored, "daily", 110.0, 100.0, 10.0},
		"zero price and no store":         {M{"price": 0.0, "previousClose": 100.0, "asOf": monday}, fakeMarket{}, "unavailable", nil, nil, nil},
		"zero meta previous reads bars":   {M{"price": 111.0, "previousClose": 0.0, "asOf": monday, "bars": []any{thursday, friday}}, fakeMarket{}, "quote", 111.0, 110.0, 0.91},
	} {
		quote := func(context.Context, string) (M, error) { return tc.quote, nil }
		row := marketContext{feed: tc.feed, quote: quote}.watchRow(context.Background(), "AAPL")
		if row["status"] != tc.status || row["last"] != tc.last || row["previousClose"] != tc.previous || row["changePct"] != tc.change {
			t.Errorf("%s: %v", name, row)
		}
	}
}

func TestMarketSession(t *testing.T) {
	weekend := marketSession(time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC), core.Chinese)
	if weekend["us"] != "休市" || weekend["usNextOpen"] != "2026-10-26 09:30 ET" || weekend["futures"] != "休市" || weekend["futuresNextOpen"] != "2026-10-25 18:00 ET" || weekend["now"] != "2026-10-24 22:00 ET" || weekend["weekday"] != "周六" {
		t.Fatal(weekend)
	}
	open := marketSession(time.Date(2026, 10, 26, 14, 35, 0, 0, time.UTC), core.Chinese)
	if open["us"] != "盘中" || open["usNextOpen"] != nil || open["futures"] != "交易中" || open["futuresNextOpen"] != nil {
		t.Fatal(open)
	}
	for at, want := range map[time.Time][2]string{
		time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC):  {"盘前", "交易中"},
		time.Date(2026, 10, 26, 21, 30, 0, 0, time.UTC): {"盘后", "日内休市"},
		time.Date(2026, 10, 30, 21, 30, 0, 0, time.UTC): {"盘后", "休市"},
		time.Date(2026, 10, 25, 22, 30, 0, 0, time.UTC): {"休市", "交易中"},
	} {
		got := marketSession(at, core.Chinese)
		if got["us"] != want[0] || got["futures"] != want[1] {
			t.Errorf("%s: %v", at, got)
		}
	}
}

type fakeMarket struct {
	spark map[string]M
	daily map[string][]any
}

func (f fakeMarket) IntradaySpark(_ context.Context, ticker string) M { return f.spark[ticker] }
func (f fakeMarket) DailyBars(_ context.Context, ticker string, count int) []any {
	bars := f.daily[ticker]
	return bars[max(0, len(bars)-count):]
}

// sparkAt builds a 5-minute series whose points end at last.
func sparkAt(last time.Time, previous float64, closes ...any) M {
	stamps := []any{}
	for i := range closes {
		stamps = append(stamps, float64(last.Add(time.Duration(i-len(closes)+1)*5*time.Minute).Unix()))
	}
	return M{"timestamp": stamps, "close": closes, "previousClose": previous, "interval": "5m"}
}

func dailyBar(day string, open, high, low, close float64) M {
	return M{"time": day + "T20:00:00.000Z", "open": open, "high": high, "low": low, "close": close, "volume": 1.0}
}

func indexRow(t *testing.T, block M, symbol string) M {
	t.Helper()
	for _, raw := range block["indexes"].([]any) {
		if row := raw.(M); row["symbol"] == symbol {
			return row
		}
	}
	t.Fatal("no row", symbol)
	return nil
}

func TestMarketBlock(t *testing.T) {
	monday := time.Date(2026, 10, 26, 14, 35, 0, 0, time.UTC)
	friday := time.Date(2026, 10, 23, 20, 0, 0, 0, time.UTC)
	spark := map[string]M{
		"SPY":   sparkAt(monday.Add(-5*time.Minute), 498, 500.0, 502.0, nil, 499.0, 503.0),
		"MES=F": sparkAt(monday.Add(-5*time.Minute), 5000, 5010.0, 5020.0),
		"XLK":   sparkAt(monday.Add(-5*time.Minute), 100, 102.0),
		"XLE":   sparkAt(monday.Add(-5*time.Minute), 100, 97.0),
		"XLU":   sparkAt(monday.Add(-5*time.Minute), 100, 100.5),
		"XLF":   sparkAt(monday.Add(-5*time.Minute), 100, 99.5),
	}
	daily := map[string][]any{
		"QQQ":  {dailyBar("2026-10-22", 400, 405, 398, 401), dailyBar("2026-10-23", 401, 410, 400, 409)},
		"SPY":  {dailyBar("2026-10-22", 495, 499, 494, 496), dailyBar("2026-10-23", 496, 500, 495, 498)},
		"MSFT": {dailyBar("2026-10-22", 420, 425, 418, 424), dailyBar("2026-10-23", 424, 430, 423, 428)},
	}
	quote := func(_ context.Context, ticker string) (M, error) {
		if ticker == "AAPL" {
			bars := []any{M{"time": "2026-10-22T13:30:00.000Z", "close": 210.0}, M{"time": "2026-10-23T13:30:00.000Z", "close": 220.0}, M{"time": "2026-10-26T13:30:00.000Z", "close": 231.0}}
			return M{"price": 231.0, "bars": bars, "asOf": "2026-10-26T14:34:00.000Z"}, nil
		}
		return nil, errors.New("down")
	}

	t.Run("spark present", func(t *testing.T) {
		block := marketContext{feed: fakeMarket{spark, daily}, quote: quote, now: monday}.block(core.WithLanguage(context.Background(), core.Chinese), []string{"AAPL", "MSFT", "ZZZZ"})
		spy := indexRow(t, block, "SPY")
		if spy["status"] != "intraday" || spy["open"] != nil || spy["high"] != nil || spy["low"] != nil || spy["rangeBasis"] != "close" || spy["firstClose"] != 500.0 || spy["maxClose"] != 503.0 || spy["minClose"] != 499.0 || spy["last"] != 503.0 || spy["previousClose"] != 498.0 || spy["changePct"] != 1.0 {
			t.Fatal(spy)
		}
		if qqq := indexRow(t, block, "QQQ"); qqq["status"] != "daily" || qqq["last"] != 409.0 || qqq["previousClose"] != 401.0 || qqq["changePct"] != 2.0 {
			t.Fatal(qqq)
		}
		if dia := indexRow(t, block, "DIA"); dia["status"] != "unavailable" || dia["last"] != nil {
			t.Fatal(dia)
		}
		if block["asOf"] != "2026-10-26 10:30 ET" || block["note"] != nil {
			t.Fatal(block["asOf"], block["note"])
		}
		sectors := block["sectors"].(M)
		leaders, laggards := sectors["leaders"].([]any), sectors["laggards"].([]any)
		if sectors["available"] != 4 || leaders[0].(M)["symbol"] != "XLK" || leaders[0].(M)["name"] != "科技" || leaders[0].(M)["asOf"] != "2026-10-26T14:30:00.000Z" || laggards[0].(M)["symbol"] != "XLE" || len(leaders) != 3 || len(laggards) != 3 || len(sectors["excluded"].([]any)) != 0 {
			t.Fatal(sectors)
		}
		watch := block["watchlist"].([]any)
		if len(watch) != 3 || watch[0].(M)["changePct"] != 5.0 || watch[0].(M)["status"] != "quote" || watch[1].(M)["status"] != "daily" || watch[1].(M)["last"] != 428.0 || watch[2].(M)["status"] != "unavailable" {
			t.Fatal(watch)
		}
	})

	t.Run("spark stale on weekend", func(t *testing.T) {
		sunday := time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC)
		stale := map[string]M{"SPY": sparkAt(friday, 496, 497.0, 498.0), "MES=F": sparkAt(friday.Add(-time.Hour), 5000, 5005.0)}
		block := marketContext{feed: fakeMarket{stale, daily}, quote: quote, now: sunday}.block(core.WithLanguage(context.Background(), core.Chinese), nil)
		if spy := indexRow(t, block, "SPY"); spy["status"] != "daily" || spy["last"] != 498.0 || spy["open"] != 496.0 {
			t.Fatal(spy)
		}
		if mes := indexRow(t, block, "MES=F"); mes["status"] != "stale" || mes["last"] != 5005.0 {
			t.Fatal(mes)
		}
		if !strings.Contains(block["note"].(string), "5 分钟快照停在") || block["watchlist"] != nil || block["session"].(M)["us"] != "休市" {
			t.Fatal(block)
		}
	})

	// A Friday sector row (a stale spark or a daily bar) is not ranked against Monday's intraday rows.
	t.Run("sectors from another session", func(t *testing.T) {
		mixed := map[string]M{"SPY": spark["SPY"], "XLK": sparkAt(friday, 100, 120.0), "XLE": sparkAt(monday.Add(-5*time.Minute), 100, 101.0)}
		bars := map[string][]any{"XLB": {dailyBar("2026-10-22", 90, 92, 89, 90), dailyBar("2026-10-23", 90, 99, 90, 99)}}
		block := marketContext{feed: fakeMarket{mixed, bars}, quote: quote, now: monday}.block(core.WithLanguage(context.Background(), core.Chinese), nil)
		sectors := block["sectors"].(M)
		leaders, excluded := sectors["leaders"].([]any), sectors["excluded"].([]any)
		if sectors["available"] != 1 || leaders[0].(M)["symbol"] != "XLE" || len(excluded) != 2 {
			t.Fatal(sectors)
		}
		for _, raw := range excluded {
			if row := raw.(M); !strings.HasPrefix(row["asOf"].(string), "2026-10-23") || row["status"] == "intraday" {
				t.Fatal(row)
			}
		}
		if block["asOf"] != "2026-10-26 10:30 ET" || !strings.Contains(block["note"].(string), "sectors.excluded") {
			t.Fatal(block["asOf"], block["note"])
		}
	})

	t.Run("store fallback only", func(t *testing.T) {
		block := marketContext{feed: fakeMarket{nil, daily}, quote: quote, now: monday}.block(core.WithLanguage(context.Background(), core.Chinese), nil)
		if spy := indexRow(t, block, "SPY"); spy["status"] != "daily" || spy["asOf"] != "2026-10-23T20:00:00.000Z" {
			t.Fatal(spy)
		}
		if block["asOf"] != "2026-10-23 16:00 ET" || !strings.Contains(block["note"].(string), "日线") {
			t.Fatal(block["asOf"], block["note"])
		}
	})
}

func TestSparkRowUsesRealOHLCWhenAvailable(t *testing.T) {
	last := time.Date(2026, 10, 26, 14, 35, 0, 0, time.UTC)
	series := sparkAt(last, 98, 101.0, 102.0)
	series["open"] = []any{100.0, 101.0}
	series["high"] = []any{103.0, 104.0}
	series["low"] = []any{99.0, 100.0}
	row, _ := sparkRow(series)
	if row["open"] != 100.0 || row["high"] != 104.0 || row["low"] != 99.0 || row["firstClose"] != nil || row["maxClose"] != nil || row["minClose"] != nil {
		t.Fatal(row)
	}
}

func TestSparkRowPartialOHLCUsesCloseRange(t *testing.T) {
	last := time.Date(2026, 10, 26, 14, 35, 0, 0, time.UTC)
	series := sparkAt(last, 98, 101.0, 102.0)
	series["open"] = []any{100.0, nil}
	series["high"] = []any{103.0, nil}
	series["low"] = []any{99.0, nil}
	row, _ := sparkRow(series)
	if row["open"] != nil || row["high"] != nil || row["low"] != nil || row["rangeBasis"] != "close" || row["firstClose"] != 101.0 || row["maxClose"] != 102.0 || row["minClose"] != 101.0 {
		t.Fatal(row)
	}
}

func TestMarketQuoteRowHonorsSparkStaleFlag(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 35, 0, 0, time.UTC)
	series := sparkAt(now.Add(-5*time.Minute), 100, 101.0, 102.0)
	series["stale"] = true
	for _, tc := range []struct {
		name   string
		daily  []any
		status string
		last   float64
	}{
		{"daily fallback", []any{dailyBar("2026-10-23", 99, 101, 98, 100)}, "daily", 100},
		{"stale spark fallback", nil, "stale", 102},
	} {
		t.Run(tc.name, func(t *testing.T) {
			feed := fakeMarket{spark: map[string]M{"SPY": series}, daily: map[string][]any{"SPY": tc.daily}}
			row, _, _ := (marketContext{feed: feed, now: now}).quoteRow(context.Background(), "SPY")
			if row["status"] != tc.status || row["last"] != tc.last {
				t.Fatal(row)
			}
		})
	}
}

// No symbol in the field or the question: the stream carries the 大盘快照 source and the prompt the market block.
func TestResearchWithoutSymbolReadsMarket(t *testing.T) {
	var prompt string
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.deepseek.com" {
			var body M
			_ = json.NewDecoder(r.Body).Decode(&body)
			prompt = encode(body)
			return textStream("大盘偏强。"), nil
		}
		return mockResponse(yahooFixture()), nil
	})
	now := time.Now().UTC()
	for _, ticker := range []string{"SPY", "QQQ"} {
		value := M{ticker: sparkAt(now.Add(-5*time.Minute), 100, 101.0, 102.0), "fetchedAt": nowISO(), "slot": now.UnixMilli()}
		if err := s.app.Cache.SetShared(context.Background(), "public:scheduled:v1:spark:"+ticker+":1d", value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	w := invoke(mux, "POST", "/api/research/run", M{"question": "开盘了 你看看怎么样", "agent": "market", "lang": "zh", "watchlist": []any{"NVDA"}}, "alice")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "大盘行情 · SPY QQQ · ") || strings.Contains(body, "尚未指定股票代码") || !strings.Contains(body, "大盘偏强") {
		t.Fatal(w.Code, body)
	}
	if !strings.Contains(prompt, "研究标的：未指定，按大盘与自选解读") || !strings.Contains(prompt, `\"watchlist\":[{`) || !strings.Contains(prompt, "大盘快照截至") {
		t.Fatal(prompt)
	}
	w = invoke(mux, "POST", "/api/research/run", M{"question": "英伟达怎么样", "agent": "technical", "lang": "zh"}, "alice")
	if body := w.Body.String(); !strings.Contains(body, "按问题识别标的 · NVDA") || !strings.Contains(body, "\"label\":\"行情 · NVDA\"") || !strings.Contains(prompt, "研究标的：NVDA") {
		t.Fatal(body)
	}
}

func TestMarketChart(t *testing.T) {
	bars := []any{dailyBar("2026-10-22", 99, 101, 98, 100), dailyBar("2026-10-23", 100, 111, 99, 110)}
	feed := fakeMarket{daily: map[string][]any{"SPY": bars, "QQQ": bars}}
	chart := marketContext{feed: feed}.chart(context.Background(), []string{"SPY", "QQQ"})
	if chart == nil || chart["symbol"] != "SPY" || len(chart["bars"].([]any)) != 2 {
		t.Fatal(chart)
	}
	if asOf := chart["provenance"].(M)["asOf"]; asOf != "2026-10-23T20:00:00.000Z" {
		t.Fatal(asOf)
	}
	if chart := (marketContext{feed: fakeMarket{daily: map[string][]any{"QQQ": bars}}}).chart(context.Background(), []string{"SPY", "QQQ"}); chart == nil || chart["symbol"] != "QQQ" {
		t.Fatal("skips an index without bars", chart)
	}
	if chart := (marketContext{feed: fakeMarket{}}).chart(context.Background(), []string{"SPY", "QQQ"}); chart != nil {
		t.Fatal(chart)
	}
}

func TestValidateResearchWatchlist(t *testing.T) {
	input, err := ValidateResearch(M{"question": "q", "watchlist": []any{" nvda ", "NASDAQ:AAPL", "NVDA"}})
	if err != nil || strings.Join(input.Watchlist, ",") != "NVDA,NASDAQ:AAPL" {
		t.Fatal(input.Watchlist, err)
	}
	long := []any{}
	for range 13 {
		long = append(long, "SPY")
	}
	for _, bad := range []any{"NVDA", []any{"bad symbol"}, []any{7}, long} {
		if _, err := ValidateResearch(M{"question": "q", "watchlist": bad}); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestLeaderWordsDoNotOverrideExplicitFutures(t *testing.T) {
	for _, question := range []string{"MES1! 会不会破 LOW", "MNQ1! WILL HOLD WELL", "LOW AND WELL"} {
		want := ""
		if strings.HasPrefix(question, "MES1!") {
			want = "MES=F"
		}
		if strings.HasPrefix(question, "MNQ1!") {
			want = "MNQ=F"
		}
		got, _ := inferSymbol(question)
		if got != want {
			t.Errorf("inferSymbol(%q)=%q want %q", question, got, want)
		}
	}
	for _, symbol := range []string{"LOW", "WELL"} {
		if got, _ := inferSymbol("$" + symbol); got != symbol {
			t.Fatal("explicit ticker suppressed", symbol, got)
		}
	}
}

// Sector-tile names stay known tickers for an empty-symbol question.
func TestTileTickersStillInferred(t *testing.T) {
	for _, symbol := range []string{"SOUN", "PDYN", "LAES", "NNE", "FLNC", "QUBT", "SBET", "INFQ", "UEC", "LUNR"} {
		if got, _ := inferSymbol(symbol + " 怎么样"); got != symbol {
			t.Errorf("inferSymbol(%q)=%q want %q", symbol+" 怎么样", got, symbol)
		}
	}
}
