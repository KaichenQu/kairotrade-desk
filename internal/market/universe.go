package market

import (
	"slices"
	"strings"
)

// dailyUniverse is the scheduled logo universe, a subset of COMPANY_LOGOS (TestDailyUniverseSync). Every sector tile
// ticker is scheduled (TestAnonymousTilesReadTheStore), so no tile holds a current quote beside a frozen chart.
var dailyUniverse = []string{
	"AAOI", "AAPL", "ADBE", "ADI", "AFRM", "ALAB", "AMAT", "AMD",
	"AMZN", "ANET", "APH", "APLD", "APP", "ARM", "ASML", "ASTS",
	"AVAV", "AVGO", "BA", "BABA", "BBAI", "BE", "BMNR", "BULL",
	"CAMT", "CAT", "CCJ", "CEG", "CELH", "CIEN", "CIFR", "CLSK",
	"CME", "CMG", "COHR", "COIN", "COST", "CRCL", "CRDO", "CRM",
	"CRWD", "CRWV", "DASH", "DDOG", "DELL", "DLR", "DPZ", "EME",
	"EMR", "ENPH", "ENTG", "EQIX", "ETN", "FIG", "FLNC", "FN",
	"FSLR", "GD", "GEV", "GFS", "GME", "GOOG", "HIMS", "HOOD",
	"HUT", "IBKR", "INFQ", "INTC", "IONQ", "IREN", "ISRG", "KLAC",
	"KTOS", "LAES", "LDOS", "LEU", "LITE", "LLY", "LMT", "LRCX",
	"LULU", "LUNR", "MA", "MARA", "MCD", "MCHP", "META", "MP",
	"MPWR", "MRVL", "MSFT", "MSTR", "MU", "NBIS", "NEE", "NET",
	"NFLX", "NKE", "NNE", "NOC", "NOW", "NVDA", "NVO", "NVT",
	"NXPI", "OKLO", "ON", "ONTO", "ORCL", "PANW", "PATH", "PDYN",
	"PL", "PLD", "PLTR", "POET", "PWR", "QBTS", "QCOM", "QQQ",
	"QUBT", "RBLX", "RDDT", "RDW", "REGN", "RGTI", "RIOT", "RKLB",
	"RTX", "SBET", "SBUX", "SHOP", "SMCI", "SMR", "SNDK", "SNOW",
	"SOFI", "SOUN", "SPY", "STM", "TEM", "TER", "TJX", "TLN",
	"TMO", "TPR", "TSLA", "TSM", "TT", "TXN", "UBER", "UEC",
	"UNH", "V", "VKTX", "VRT", "VST", "WDC", "WMT", "WULF",
	"ZTS",
}

// hotUniverse: broker hot and turnover lists plus public mention trackers, read 2026-10-30; names already in dailyUniverse, homeDailyUniverse or leaderTickers are left out.
var hotUniverse = []string{
	"MRNA", "SOXL", "SOXS", "TQQQ", "SQQQ", "TSLL", "NVDL", "AMC",
	"NVCR", "RIVN", "GLD", "SLV", "IBIT", "SPCX", "DJT", "NOK",
	"NU", "AAL", "GRAB", "RKT", "ADT", "KVUE", "SNAP", "CMCSA",
	"MPT", "RIG", "VALE", "PFE", "F", "CDE", "ONDS", "SKHY",
	"STX", "PINS", "NIO", "AUR", "PLUG", "OPEN", "RXRX", "IOVA",
	"HL", "BTG", "DNN", "HPQ", "OWL", "PURR",
	// Watchlist tiles no other list schedules; an anonymous click reads only the store (TestAnonymousTilesReadTheStore).
	"ARKQ", "GLXY", "ITA", "QTUM", "SMH", "SOXX",
}

func homeDailyUniverse() []string {
	symbols := []string{"NVDA", "SPY", "QQQ", "DIA", "IWM", "VTI", "RSP", "MES=F", "MNQ=F", "MGC=F", "MCL=F"}
	for _, sector := range sectors {
		symbols = append(symbols, sector.ticker)
	}
	return symbols
}

// futuresSeries mirrors the default futures in Watchlist.tsx and HomeMarketTable.tsx.
var futuresSeries = []string{
	"CME_MINI:MES1!", "CME_MINI:MNQ1!", "COMEX_MINI:MGC1!", "NYMEX:MCL1!",
}

var storedTimeframes = []string{"5m", "15m", "1h", "1d"}

// tileQuoteUniverse mirrors Watchlist's sector and futures tiles; the logo names come from dailyUniverse.
var tileQuoteUniverse = append(slices.Clone(dailyUniverse),
	"ARKQ", "GLXY", "ITA", "QTUM", "SMH", "SOXX",
	"XLB", "XLC", "XLE", "XLF", "XLI", "XLK", "XLP", "XLRE", "XLU", "XLV", "XLY",
	"MES=F", "MNQ=F", "MGC=F", "MCL=F",
)

// tileSeriesRoots mirrors the SECTORS table in web/src/lib/sectors.ts, in file order (TestTileSeriesUniverseSyncAndAnonymousReads).
var tileSeriesRoots = []string{
	"NASDAQ:SMCI", "NASDAQ:NVDA", "NYSE:DELL", "NYSE:TSM", "NASDAQ:CAMT", "NASDAQ:NXPI",
	"NASDAQ:AVGO", "NASDAQ:TXN", "NASDAQ:ASML", "NASDAQ:MU", "NASDAQ:AMAT", "NASDAQ:LRCX",
	"NASDAQ:MRVL", "NASDAQ:QCOM", "NASDAQ:KLAC", "NASDAQ:MPWR", "NASDAQ:AMD", "NASDAQ:INTC",
	"NASDAQ:WDC", "NASDAQ:SNDK", "NASDAQ:ARM", "NASDAQ:GFS", "NASDAQ:ADI", "NASDAQ:MCHP",
	"NASDAQ:ON", "NYSE:STM", "NASDAQ:TER", "NYSE:ONTO", "NASDAQ:ENTG", "NASDAQ:AAOI",
	"NASDAQ:LITE", "NASDAQ:CRDO", "NYSE:COHR", "NYSE:ANET", "NYSE:APH", "NASDAQ:ALAB",
	"NYSE:FN", "NYSE:CIEN", "NASDAQ:POET", "NASDAQ:SOUN", "NASDAQ:PLTR", "NYSE:FIG",
	"NYSE:ORCL", "NYSE:BBAI", "NYSE:CRM", "NYSE:PATH", "NASDAQ:MSFT", "NYSE:RBLX",
	"NASDAQ:AMZN", "NASDAQ:ADBE", "NASDAQ:NFLX", "NASDAQ:AAPL", "NASDAQ:GOOG", "NYSE:RDDT",
	"NASDAQ:META", "NASDAQ:CRWD", "NASDAQ:PANW", "NYSE:NET", "NYSE:NOW", "NYSE:SNOW",
	"NASDAQ:DDOG", "NASDAQ:SHOP", "NASDAQ:APP", "NASDAQ:TEM", "NASDAQ:NBIS", "NASDAQ:CRWV",
	"NASDAQ:APLD", "NYSE:DLR", "NYSE:VRT", "NASDAQ:EQIX", "NYSE:EME", "NYSE:PLD",
	"NYSE:INFQ", "NASDAQ:RGTI", "NASDAQ:QBTS", "NYSE:IONQ", "NASDAQ:QUBT", "NASDAQ:LAES",
	"NASDAQ:PDYN", "NASDAQ:ASTS", "NASDAQ:KTOS", "NASDAQ:RKLB", "NYSE:RDW", "NASDAQ:LUNR",
	"NYSE:PL", "NASDAQ:AVAV", "NYSE:RTX", "NYSE:LMT", "NYSE:GD", "NYSE:NOC",
	"NYSE:BA", "NYSE:LDOS", "NYSE:CRCL", "NASDAQ:COIN", "NASDAQ:HOOD", "NASDAQ:SOFI",
	"NASDAQ:IBKR", "NASDAQ:BULL", "NYSE:V", "NYSE:MA", "NASDAQ:CME", "NYSE:GME",
	"NASDAQ:MSTR", "NASDAQ:GLXY", "NASDAQ:AFRM", "NASDAQ:IREN", "NASDAQ:MARA", "NASDAQ:RIOT",
	"NASDAQ:CLSK", "NASDAQ:WULF", "NASDAQ:CIFR", "NASDAQ:HUT", "NASDAQ:SBET", "NYSE:BMNR",
	"NYSE:BABA", "NYSE:MCD", "NASDAQ:DPZ", "NYSE:NKE", "NASDAQ:SBUX", "NYSE:TPR",
	"NYSE:TJX", "NASDAQ:WMT", "NYSE:UBER", "NASDAQ:DASH", "NYSE:CMG", "NASDAQ:COST",
	"NASDAQ:LULU", "NASDAQ:CELH", "NYSE:TMO", "NYSE:UNH", "NYSE:LLY", "NYSE:ZTS",
	"NASDAQ:REGN", "NYSE:NVO", "NASDAQ:VKTX", "NYSE:HIMS", "NASDAQ:ISRG", "NASDAQ:FLNC",
	"NYSE:BE", "NYSE:MP", "NYSE:CCJ", "NYSE:VST", "NYSE:NEE", "NYSE:GEV",
	"NYSE:EMR", "NASDAQ:TSLA", "NYSE:ETN", "NYSE:PWR", "NYSE:TT", "NYSE:NVT",
	"NYSE:CAT", "NYSE:OKLO", "NYSE:SMR", "NASDAQ:CEG", "NASDAQ:TLN", "AMEX:UEC",
	"NYSE:LEU", "NASDAQ:NNE", "NASDAQ:FSLR", "NASDAQ:ENPH", "CBOE:ARKQ", "AMEX:XLC",
	"AMEX:XLF", "AMEX:XLK", "NASDAQ:QTUM", "AMEX:XLU", "AMEX:XLI", "AMEX:XLRE",
	"AMEX:XLB", "AMEX:XLE", "AMEX:XLV", "AMEX:XLP", "AMEX:XLY", "NASDAQ:SMH",
	"NASDAQ:SOXX", "CBOE:ITA", "NASDAQ:QQQ", "AMEX:SPY",
}

// tileTimeframes are the intraday tile series; 1d stays in the daily store.
var tileTimeframes = []string{"5m", "15m", "1h"}

// tileSeriesIDs lists the tile series in sectors.ts order.
var tileSeriesIDs = func() []string {
	ids := []string{}
	for _, root := range tileSeriesRoots {
		for _, tf := range tileTimeframes {
			ids = append(ids, root+":"+tf)
		}
	}
	return ids
}()

var tileSeriesSet = func() map[string]bool {
	set := map[string]bool{}
	for _, id := range tileSeriesIDs {
		set[id] = true
	}
	return set
}()

// tileSeries runs on every bars read, so it is a map lookup.
func tileSeries(id string) bool { return tileSeriesSet[id] }

var tileRootSet = func() map[string]bool {
	set := map[string]bool{}
	for _, root := range tileSeriesRoots {
		set[root] = true
	}
	return set
}()

// tileSignedIn: a tile's intraday series and its 4h and 1w, which signed-in reads fetch on demand, come from the same
// personal feed session, so they are signed-in reads even once a signed-in read has registered the id.
func tileSignedIn(id string) bool {
	at := strings.LastIndex(id, ":")
	return tileSeries(id) || at > 0 && (id[at+1:] == "4h" || id[at+1:] == "1w") && tileRootSet[id[:at]]
}
