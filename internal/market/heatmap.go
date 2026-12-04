package market

import (
	"context"
	"errors"
	"kairotrade/internal/core"
	"net/http"
)

type sectorDefinition struct {
	id     string
	label  core.Bilingual
	ticker string
}

var sectors = []sectorDefinition{{"technology", core.Copy("科技", "Technology"), "XLK"}, {"financials", core.Copy("金融", "Financials"), "XLF"}, {"healthcare", core.Copy("医疗保健", "Health Care"), "XLV"}, {"consumer-discretionary", core.Copy("可选消费", "Consumer Discretionary"), "XLY"}, {"consumer-staples", core.Copy("必需消费", "Consumer Staples"), "XLP"}, {"energy", core.Copy("能源", "Energy"), "XLE"}, {"industrials", core.Copy("工业", "Industrials"), "XLI"}, {"materials", core.Copy("原材料", "Materials"), "XLB"}, {"utilities", core.Copy("公用事业", "Utilities"), "XLU"}, {"real-estate", core.Copy("房地产", "Real Estate"), "XLRE"}, {"communication-services", core.Copy("通信服务", "Communication Services"), "XLC"}}

// shortcut: static top holdings of each SPDR sector ETF as of mid-2026, refresh from ssga.com holdings when weights shift or a name leaves the index.
var sectorLeaders = map[string][][2]string{
	"technology":             {{"NVDA", "NVIDIA"}, {"AAPL", "Apple"}, {"MSFT", "Microsoft"}, {"AVGO", "Broadcom"}, {"ORCL", "Oracle"}, {"PLTR", "Palantir"}, {"AMD", "AMD"}, {"CSCO", "Cisco"}},
	"financials":             {{"BRK.B", "Berkshire Hathaway"}, {"JPM", "JPMorgan Chase"}, {"V", "Visa"}, {"MA", "Mastercard"}, {"BAC", "Bank of America"}, {"WFC", "Wells Fargo"}, {"GS", "Goldman Sachs"}, {"MS", "Morgan Stanley"}},
	"healthcare":             {{"LLY", "Eli Lilly"}, {"JNJ", "Johnson & Johnson"}, {"ABBV", "AbbVie"}, {"UNH", "UnitedHealth"}, {"MRK", "Merck"}, {"TMO", "Thermo Fisher"}, {"ABT", "Abbott"}, {"ISRG", "Intuitive Surgical"}},
	"consumer-discretionary": {{"AMZN", "Amazon"}, {"TSLA", "Tesla"}, {"HD", "Home Depot"}, {"MCD", "McDonald's"}, {"BKNG", "Booking"}, {"TJX", "TJX"}, {"LOW", "Lowe's"}, {"SBUX", "Starbucks"}},
	"consumer-staples":       {{"WMT", "Walmart"}, {"COST", "Costco"}, {"PG", "Procter & Gamble"}, {"KO", "Coca-Cola"}, {"PM", "Philip Morris"}, {"PEP", "PepsiCo"}, {"MDLZ", "Mondelez"}, {"MO", "Altria"}},
	"energy":                 {{"XOM", "Exxon Mobil"}, {"CVX", "Chevron"}, {"COP", "ConocoPhillips"}, {"WMB", "Williams"}, {"EOG", "EOG Resources"}, {"KMI", "Kinder Morgan"}, {"SLB", "SLB"}, {"PSX", "Phillips 66"}},
	"industrials":            {{"GE", "GE Aerospace"}, {"CAT", "Caterpillar"}, {"RTX", "RTX"}, {"UBER", "Uber"}, {"GEV", "GE Vernova"}, {"BA", "Boeing"}, {"UNP", "Union Pacific"}, {"HON", "Honeywell"}},
	"materials":              {{"LIN", "Linde"}, {"SHW", "Sherwin-Williams"}, {"NEM", "Newmont"}, {"ECL", "Ecolab"}, {"FCX", "Freeport-McMoRan"}, {"APD", "Air Products"}, {"CTVA", "Corteva"}, {"MLM", "Martin Marietta"}},
	"utilities":              {{"NEE", "NextEra Energy"}, {"SO", "Southern"}, {"CEG", "Constellation Energy"}, {"DUK", "Duke Energy"}, {"VST", "Vistra"}, {"AEP", "American Electric Power"}, {"SRE", "Sempra"}, {"D", "Dominion Energy"}},
	"real-estate":            {{"PLD", "Prologis"}, {"WELL", "Welltower"}, {"AMT", "American Tower"}, {"EQIX", "Equinix"}, {"SPG", "Simon Property"}, {"O", "Realty Income"}, {"DLR", "Digital Realty"}, {"PSA", "Public Storage"}},
	"communication-services": {{"META", "Meta"}, {"GOOGL", "Alphabet"}, {"NFLX", "Netflix"}, {"TTWO", "Take-Two"}, {"EA", "Electronic Arts"}, {"DIS", "Disney"}, {"T", "AT&T"}, {"VZ", "Verizon"}},
}

// leaderTickers lists every sector leader in Yahoo spelling, in sector order, for the scheduled quote and intraday universes.
func leaderTickers() []string {
	out := []string{}
	for _, sector := range sectors {
		for _, leader := range sectorLeaders[sector.id] {
			out = append(out, toYahoo(leader[0]))
		}
	}
	return out
}

func (s *Service) sectorRow(def sectorDefinition, q M, stale bool, lang core.Language) M {
	fetched := parseISO(q["fetchedAt"])
	age := s.now().Sub(fetched)
	p, pok := number(q["price"])
	prev, pvok := number(q["prevClose"])
	change, cok := number(q["changePct"])
	valid := pok && pvok && cok && p > 0 && prev > 0 && validISO(q["asOf"]) && !fetched.IsZero() && age >= 0 && age < publicSnapshotTTL && (str(q["currency"]) == "" || str(q["currency"]) == "USD")
	leaders := []M{}
	for _, leader := range sectorLeaders[def.id] {
		leaders = append(leaders, M{"symbol": leader[0], "name": leader[1]})
	}
	row := M{"id": def.id, "label": def.label.Text(lang), "labelEn": def.label.Text(core.English), "ticker": def.ticker, "leaders": leaders, "price": nil, "previousClose": nil, "changePct": nil, "asOf": nil, "fetchedAt": nil, "currency": "USD", "status": "unavailable", "delayed": true, "provenance": M{"id": "yahoo", "label": "Yahoo Finance", "url": "https://finance.yahoo.com/quote/" + def.ticker + "/"}}
	if valid {
		status := "ready"
		if stale {
			status = "stale"
		}
		row["price"], row["previousClose"], row["changePct"], row["asOf"], row["fetchedAt"], row["status"] = p, prev, change, q["asOf"], q["fetchedAt"], status
	}
	return row
}

func (s *Service) collectHeatmap(ctx context.Context) (M, error) {
	lang := core.ContextLanguage(ctx)
	rows := make([]any, 0, len(sectors))
	available, latest := 0, ""
	stale := false
	for _, def := range sectors {
		q := s.publicSnapshot(ctx, kindQuote, def.ticker)
		row := s.sectorRow(def, q, q != nil && missedWindow(q["slot"], s.now()), lang)
		if row["status"] != "unavailable" {
			available++
			stale = stale || row["status"] == "stale"
			if at := str(row["fetchedAt"]); at > latest {
				latest = at
			}
		}
		rows = append(rows, row)
	}
	if available == 0 {
		return nil, errors.New("No sector quotes")
	}
	status := "ready"
	if available < len(sectors) {
		status = "partial"
	} else if stale {
		status = "stale"
	}
	return M{"market": "us", "currency": "USD", "timezone": "America/New_York", "session": "regular", "universe": "us-sector-etfs", "supportedMarkets": []string{"us"}, "metric": "regular_market_change_pct", "status": status, "checkedAt": iso(s.now()), "fetchedAt": latest, "cached": true, "stale": stale, "cacheSeconds": 43200, "coverage": M{"available": available, "total": len(sectors)}, "sectors": rows}, nil
}

func (s *Service) heatmap(w http.ResponseWriter, r *http.Request) {
	market, ok := query(r, "market", "us")
	if !ok || (market != "us" && market != "cn") {
		core.JSON(w, 400, M{"code": "INVALID_MARKET", "error": core.RequestLanguage(r).Text("市场参数无效。", "Choose a valid market."), "supportedMarkets": []string{"us"}})
		return
	}
	if market == "cn" {
		core.JSON(w, 501, M{"code": "MARKET_NOT_CONFIGURED", "error": core.RequestLanguage(r).Text("A股行业行情尚未配置。", "Mainland China sector data is not configured."), "market": "cn", "supportedMarkets": []string{"us"}})
		return
	}
	value, err := s.collectHeatmap(core.WithRequestLanguage(r, "").Context())
	if err != nil {
		core.JSON(w, 503, M{"code": "SNAPSHOT_PENDING", "error": core.RequestLanguage(r).Text("行业行情正在准备，请稍后再试。", "Sector data is being updated. Check back shortly."), "market": "us", "fetchedAt": nil, "retryAfterSeconds": 60, "coverage": M{"available": 0, "total": len(sectors)}, "sectors": []any{}})
		return
	}
	if value["status"] == "partial" {
		disableSnapshotCache(w)
	}
	core.JSON(w, 200, value)
}
