package market

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

// ValidPublicSymbol uses the market read validator for shared sentiment identifiers.
func ValidPublicSymbol(symbol string) bool { return symbolRE.MatchString(symbol) }

var sentimentSectors = []struct {
	name    string
	tickers []string
}{
	{"SEMICONDUCTORS", strings.Fields("SMCI NVDA DELL TSM CAMT NXPI AVGO TXN ASML MU AMAT LRCX MRVL QCOM KLAC MPWR AMD INTC WDC SNDK ARM GFS ADI MCHP ON STM TER ONTO ENTG")},
	{"AI NETWORKING", strings.Fields("AAOI LITE CRDO COHR ANET APH ALAB FN CIEN POET")},
	{"SOFTWARE & INTERNET", strings.Fields("SOUN PLTR FIG ORCL BBAI CRM PATH MSFT RBLX AMZN ADBE NFLX AAPL GOOG RDDT META CRWD PANW NET NOW SNOW DDOG SHOP APP TEM")},
	{"AI INFRA / DATA CENTER", strings.Fields("NBIS CRWV APLD DLR VRT EQIX EME PLD")},
	{"QUANTUM", strings.Fields("INFQ RGTI QBTS IONQ QUBT LAES")},
	{"SPACE & DEFENSE", strings.Fields("PDYN ASTS KTOS RKLB RDW LUNR PL AVAV RTX LMT GD NOC BA LDOS")},
	{"FINTECH / CRYPTO", strings.Fields("CRCL COIN HOOD SOFI IBKR BULL V MA CME GME MSTR GLXY AFRM IREN MARA RIOT CLSK WULF CIFR HUT SBET BMNR")},
	{"CONSUMER", strings.Fields("BABA MCD DPZ NKE SBUX TPR TJX WMT UBER DASH CMG COST LULU CELH")},
	{"HEALTHCARE", strings.Fields("TMO UNH LLY ZTS REGN NVO VKTX HIMS ISRG")},
	{"INDUSTRIALS / ENERGY", strings.Fields("FLNC BE MP CCJ VST NEE GEV EMR TSLA ETN PWR TT NVT CAT OKLO SMR CEG TLN UEC LEU NNE FSLR ENPH")},
	{"SECTOR ETFS", strings.Fields("ARKQ XLC XLF XLK QTUM XLU XLI XLRE XLB XLE XLV XLP XLY SMH SOXX ITA QQQ SPY")},
}

// SentimentBase ranks the sector universe using only the last five stored daily bars.
func SentimentBase(ctx context.Context, cache *core.Cache) ([]string, error) {
	scores := map[string]float64{}
	now := time.Now().UTC()
	cutoff := now.Truncate(24*time.Hour).AddDate(0, 0, -9).Unix()
	invalid := 0
	defer func() {
		if invalid > 0 {
			slog.Default().Warn("sentiment_daily_invalid", "series", invalid)
		}
	}()
	for _, group := range sentimentSectors {
		for _, ticker := range group.tickers {
			var series ohlcvSeries
			hit, err := cache.Get(ctx, dailyKey(ticker), &series)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				invalid++
				continue
			}
			count := len(series.T)
			if !hit || count == 0 {
				continue
			}
			if len(series.C) != count || len(series.V) != count {
				invalid++
				continue
			}
			sum, used, valid := 0.0, 0, true
			for i := count - 1; i >= 0 && used < 5; i-- {
				if series.T[i] < cutoff || series.T[i] > now.Unix() {
					continue
				}
				value := series.C[i] * series.V[i]
				valid = valid && series.C[i] > 0 && series.V[i] >= 0 && !math.IsInf(value, 0) && !math.IsNaN(value)
				sum += value
				used++
			}
			if valid && used > 0 && sum > 0 && !math.IsInf(sum, 0) {
				scores[ticker] = sum / float64(used)
			}
		}
	}
	groups := [][]string{{}}
	for i, group := range sentimentSectors {
		if i < 5 {
			groups[0] = append(groups[0], group.tickers...)
		} else {
			groups = append(groups, slices.Clone(group.tickers))
		}
	}
	out := []string{}
	for i, tickers := range groups {
		slices.SortFunc(tickers, func(a, b string) int {
			av, aok := scores[a]
			bv, bok := scores[b]
			if aok != bok {
				if aok {
					return -1
				}
				return 1
			}
			if av > bv {
				return -1
			}
			if av < bv {
				return 1
			}
			return strings.Compare(a, b)
		})
		limit := 3
		if i == 0 {
			limit = 10
		}
		out = append(out, tickers[:min(limit, len(tickers))]...)
	}
	return out, nil
}

// SentimentEligible accepts the scheduled public universe or an existing daily series, without upstream calls.
func SentimentEligible(ctx context.Context, cache *core.Cache, symbol string) bool {
	if !ValidPublicSymbol(symbol) {
		return false
	}
	for _, universe := range [][]string{dailyUniverse, hotUniverse, homeDailyUniverse(), tileQuoteUniverse, leaderTickers()} {
		if slices.Contains(universe, symbol) {
			return true
		}
	}
	var series ohlcvSeries
	hit, err := cache.Get(ctx, dailyKey(symbol), &series)
	return err == nil && hit && len(series.T) > 0 && len(series.C) == len(series.T) && len(series.V) == len(series.T)
}
