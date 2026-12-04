package market

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const cotURL = "https://publicreporting.cftc.gov/resource/6dca-aqww.json"

var cotContractSuffix = regexp.MustCompile(`(?:[0-9]+!|=F)$`)

func cotSymbol(symbol string) string {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if _, contract, found := strings.Cut(symbol, ":"); found {
		symbol = contract
	}
	symbol = cotContractSuffix.ReplaceAllString(symbol, "")
	switch symbol {
	case "ES", "MES":
		return "ES"
	case "NQ", "MNQ":
		return "NQ"
	}
	return ""
}

type cotRow struct {
	Market       string `json:"market_and_exchange_names"`
	Date         string `json:"report_date_as_yyyy_mm_dd"`
	Code         string `json:"cftc_contract_market_code"`
	OpenInterest string `json:"open_interest_all"`
	Long         string `json:"noncomm_positions_long_all"`
	Short        string `json:"noncomm_positions_short_all"`
	LongChange   string `json:"change_in_noncomm_long_all"`
	ShortChange  string `json:"change_in_noncomm_short_all"`
}

func (s *Service) fetchCOT(ctx context.Context) (M, error) {
	// syncPublicItem gates each slot; official sources still require the shared cache.
	if s.app.Cache.Status()["configured"] != true {
		return nil, core.ErrCacheUnavailable
	}
	query := url.Values{"$where": {"cftc_contract_market_code in('13874A','209742')"}, "$order": {"report_date_as_yyyy_mm_dd DESC"}, "$limit": {"24"}}
	var raw []cotRow
	if err := s.officialJSON(ctx, http.MethodGet, cotURL+"?"+query.Encode(), "KairoTrade/1.0", nil, 1<<20, &raw); err != nil {
		return nil, err
	}
	return normalizeCOT(raw, s.now())
}

func normalizeCOT(raw []cotRow, now time.Time) (M, error) {
	markets := M{}
	asOf := ""
	sort.SliceStable(raw, func(i, j int) bool { return raw[i].Date > raw[j].Date })
	seen := map[string]bool{}
	for _, row := range raw {
		symbol := map[string]string{"13874A": "ES", "209742": "NQ"}[row.Code]
		if symbol == "" || len(row.Date) < 10 {
			continue
		}
		date := row.Date[:10]
		d, err := time.Parse("2006-01-02", date)
		if err != nil || d.After(now) || seen[symbol+date] {
			continue
		}
		values := make([]int64, 5)
		valid := true
		for i, text := range []string{row.Long, row.Short, row.LongChange, row.ShortChange, row.OpenInterest} {
			v, err := strconv.ParseInt(text, 10, 32)
			if err != nil || ((i == 0 || i == 1 || i == 4) && v < 0) {
				valid = false
				break
			}
			values[i] = v
		}
		if !valid {
			continue
		}
		market := obj(markets[symbol])
		reports := arr(market["reports"])
		if len(reports) >= 8 {
			continue
		}
		seen[symbol+date] = true
		reports = append(reports, M{"date": date, "nonCommercialLong": values[0], "nonCommercialShort": values[1], "net": values[0] - values[1], "netChange": values[2] - values[3], "openInterest": values[4]})
		markets[symbol] = M{"market": row.Market, "reports": reports}
		if date > asOf {
			asOf = date
		}
	}
	if len(markets) != 2 {
		return nil, errors.New("CFTC observations unavailable")
	}
	return M{"status": "ready", "items": markets, "asOf": asOf, "fetchedAt": iso(now)}, nil
}

func (s *Service) COT(w http.ResponseWriter, r *http.Request) {
	symbols := r.URL.Query()["symbol"]
	if len(symbols) != 1 || cotSymbol(symbols[0]) == "" {
		core.JSON(w, 400, M{"code": "INVALID_SYMBOL", "error": core.RequestLanguage(r).Text("请选择 ES、NQ、MES 或 MNQ。", "Choose ES, NQ, MES, or MNQ.")})
		return
	}
	body, status := s.cotData(core.WithRequestLanguage(r, "").Context(), cotSymbol(symbols[0]))
	w.Header().Set("Cache-Control", "no-store")
	core.JSON(w, status, body)
}

func (s *Service) cotData(ctx context.Context, symbol string) (M, int) {
	extra := M{"symbol": symbol, "market": nil, "reports": []any{}, "updatedAt": nil}
	var body M
	var status int
	if s.app.Cache == nil {
		body, status = s.officialBody(ctx, "cot", core.CacheResult[M]{}, core.ErrCacheUnavailable, extra)
	} else if value := s.publicSnapshot(ctx, kindCOT, "us"); value != nil {
		selected := obj(obj(value["items"])[symbol])
		extra["market"], extra["reports"], extra["updatedAt"] = selected["market"], selected["reports"], value["fetchedAt"]
		body, status = s.officialBody(ctx, "cot", s.officialResult(value), nil, extra)
	} else {
		body, status = s.officialPending(ctx, "cot", extra)
	}
	delete(body, "items")
	return body, status
}
