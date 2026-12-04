// Known symbols remain available for search and recognition independently of logo artwork.
export const COMPANY_LOGOS = new Set([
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
]);
export const VECTOR_COMPANY_LOGOS = new Set(["ASML", "KLAC", "LRCX", "MRVL"]);


declare const __COMPANY_LOGO_FILES__: string[];
declare const __BRAND_LOGO_FILES__: string[];

export function companyLogoFile(ticker: string) {
  const file = `${ticker}.${VECTOR_COMPANY_LOGOS.has(ticker) ? "svg" : "png"}`;
  return COMPANY_LOGOS.has(ticker) && __COMPANY_LOGO_FILES__.includes(file) ? file : null;
}

export function hasBrandLogo(file: string) {
  return __BRAND_LOGO_FILES__.includes(file);
}
