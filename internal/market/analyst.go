package market

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type analystRecommendation struct {
	Symbol     string `json:"symbol"`
	Period     string `json:"period"`
	StrongBuy  *int64 `json:"strongBuy"`
	Buy        *int64 `json:"buy"`
	Hold       *int64 `json:"hold"`
	Sell       *int64 `json:"sell"`
	StrongSell *int64 `json:"strongSell"`
}

func normalizeAnalyst(raw []analystRecommendation, symbol string, now time.Time) (M, error) {
	if raw == nil {
		return nil, errors.New("invalid recommendation response")
	}
	rows := []any{}
	seen := map[string]bool{}
	for _, row := range raw {
		period, err := time.Parse("2006-01-02", row.Period)
		if err != nil || period.Day() != 1 || period.After(now) || row.Symbol != symbol {
			continue
		}
		counts := []*int64{row.StrongBuy, row.Buy, row.Hold, row.Sell, row.StrongSell}
		valid, total := true, int64(0)
		for _, count := range counts {
			if count == nil || *count < 0 || *count > 1000000 {
				valid = false
				break
			}
			total += *count
		}
		if !valid {
			continue
		}
		if seen[row.Period] {
			return nil, errors.New("duplicate recommendation period")
		}
		seen[row.Period] = true
		rows = append(rows, M{"period": row.Period, "strongBuy": *row.StrongBuy, "buy": *row.Buy, "hold": *row.Hold, "sell": *row.Sell, "strongSell": *row.StrongSell, "analystCount": total})
	}
	if len(raw) > 0 && len(rows) == 0 {
		return nil, errors.New("recommendations unavailable")
	}
	sort.Slice(rows, func(i, j int) bool { return str(obj(rows[i])["period"]) > str(obj(rows[j])["period"]) })
	var latest any
	if len(rows) > 0 {
		latest = rows[0]
		period, _ := time.Parse("2006-01-02", str(obj(latest)["period"]))
		cutoff := period.AddDate(0, -5, 0).Format("2006-01-02")
		for i, item := range rows {
			if str(obj(item)["period"]) < cutoff {
				rows = rows[:i]
				break
			}
		}
	}
	return M{"status": "ready", "symbol": symbol, "latest": latest, "history": rows, "priceTarget": nil, "priceTargetStatus": "unverified", "fetchedAt": iso(now), "cacheSeconds": 43200}, nil
}

func (s *Service) analystIDs(ctx context.Context) []string {
	ids := s.analystSymbols(ctx)
	if len(ids) == 0 || s.finnhubCooldown(ctx, "/stock/recommendation") != nil {
		return nil
	}
	return s.boundedDueID(ctx, kindAnalyst, ids)
}

func (s *Service) analystSymbols(ctx context.Context) []string {
	if s.app.Get("FINNHUB_API_KEY", "") == "" {
		return nil
	}
	tickers := s.publicSnapshot(ctx, kindSECTickers, "us")
	ids := []string{}
	for _, symbol := range s.publicEntries(ctx, kindAnalyst, []string{"NVDA"}) {
		if secSymbol.MatchString(symbol) && n(obj(obj(tickers["tickers"])[strings.ReplaceAll(symbol, ".", "-")])["cik"]) > 0 {
			ids = append(ids, symbol)
		}
	}
	return ids
}

func (s *Service) fetchAnalyst(ctx context.Context, symbol string) (M, error) {
	key := s.app.Get("FINNHUB_API_KEY", "")
	if key == "" || !secSymbol.MatchString(symbol) {
		return nil, errors.New("analyst source not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var raw []analystRecommendation
	err := s.finnhubJSON(ctx, "/stock/recommendation", url.Values{"symbol": {symbol}}, &raw)
	if err != nil {
		return nil, errFinnhubUnavailable
	}
	return normalizeAnalyst(raw, symbol, s.now())
}

func (s *Service) Analyst(w http.ResponseWriter, r *http.Request) {
	symbol, valid := query(r, "symbol", "")
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	w.Header().Set("Cache-Control", "no-store")
	if !valid || !secSymbol.MatchString(symbol) {
		core.JSON(w, 400, M{"code": "INVALID_SYMBOL", "error": core.RequestLanguage(r).Text("请提供有效的股票代码。", "Enter a valid stock ticker.")})
		return
	}
	if s.app.Get("FINNHUB_API_KEY", "") == "" {
		core.JSON(w, 503, M{"code": "ANALYST_NOT_CONFIGURED", "error": core.RequestLanguage(r).Text("分析师评级服务尚未配置。", "Analyst ratings are not configured.")})
		return
	}
	tickers := s.publicSnapshot(r.Context(), kindSECTickers, "us")
	if tickers == nil {
		core.JSON(w, 503, M{"code": "SNAPSHOT_PENDING", "error": core.RequestLanguage(r).Text("股票代码目录准备中。", "The listed company directory is being updated."), "retryAfterSeconds": 60})
		return
	}
	if n(obj(obj(tickers["tickers"])[strings.ReplaceAll(symbol, ".", "-")])["cik"]) <= 0 {
		core.JSON(w, 404, M{"code": "SYMBOL_NOT_FOUND", "error": core.RequestLanguage(r).Text("股票代码目录中没有该标的。", "The ticker was not found in the listed company directory."), "symbol": symbol})
		return
	}
	s.registerPublic(r.Context(), kindAnalyst, []string{symbol}, 50)
	value := s.publicSnapshot(r.Context(), kindAnalyst, symbol)
	cooldown := s.finnhubCooldown(r.Context(), "/stock/recommendation")
	if value == nil {
		if cooldown != nil {
			core.JSON(w, 503, M{"code": "ANALYST_UNAVAILABLE", "error": core.RequestLanguage(r).Text("分析师评级暂不可用。", "Analyst ratings are temporarily unavailable."), "symbol": symbol, "retryAfterSeconds": int(parseISO(cooldown["until"]).Sub(s.now()).Seconds()), "retryAt": cooldown["until"]})
			return
		}
		core.JSON(w, 503, M{"code": "SNAPSHOT_PENDING", "error": core.RequestLanguage(r).Text("分析师评级正在准备，请稍后再试。", "Analyst ratings are being updated. Check back shortly."), "symbol": symbol, "retryAfterSeconds": 60})
		return
	}
	out := M{}
	for key, value := range value {
		out[key] = value
	}
	out["cached"], out["stale"] = true, missedWindow(value["slot"], s.now())
	if cooldown != nil {
		out["stale"], out["unavailable"], out["code"], out["retryAt"] = true, true, "ANALYST_UNAVAILABLE", cooldown["until"]
	}
	if out["stale"] == true {
		out["status"] = "stale"
	}
	core.JSON(w, 200, out)
}
