#!/bin/sh
# Fetch keyless Yahoo Finance chart history for the structure replay (internal/priceaction/replay_test.go) into the
# gitignored .cache/pa-replay. One request per second, no auth; the request carries only the ticker. Yahoo's chart
# OHLC is split-adjusted, not dividend-adjusted. Run it where outbound HTTPS is allowed.
set -eu
out=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)/.cache/pa-replay
mkdir -p "$out/1d" "$out/1h"
# About 60 liquid US stocks across sectors, the main indexes and the sector ETFs: today's names, so survivorship-biased.
daily="AAPL MSFT NVDA AMZN GOOGL META AVGO ORCL CRM ADBE AMD INTC CSCO QCOM TXN IBM
JPM BAC WFC GS MS C SCHW BLK AXP V MA
UNH JNJ LLY PFE MRK ABBV TMO ABT AMGN
WMT COST HD MCD NKE SBUX PG KO PEP TGT LOW TSLA
XOM CVX COP SLB
CAT BA GE HON UPS DE LMT
DIS NFLX T VZ CMCSA
NEE DUK AMT LIN
SPY QQQ IWM DIA XLK XLF XLE XLV XLY XLP XLI XLU XLB XLRE XLC"
hourly="SPY QQQ IWM DIA AAPL MSFT NVDA AMZN META GOOGL JPM XOM TSLA"
get() {
  curl -fsS -m 30 -A 'Mozilla/5.0' "https://query1.finance.yahoo.com/v8/finance/chart/$1?$2" -o "$3"
  sleep 1
}
now=$(date +%s)
for s in $daily; do get "$s" "period1=1577836800&period2=$now&interval=1d" "$out/1d/$s.json"; done
for s in $hourly; do get "$s" "range=730d&interval=1h&includePrePost=false" "$out/1h/$s.json"; done
