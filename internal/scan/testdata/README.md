# Scan fixtures

| File | Contract |
|---|---|
| `assets.json`, `snapshots.json`, `finnhub.json` | Recorded provider field shapes; all credentials and values are fixtures |
| `screens.json` | Rule boundaries, overlapping scans, missing inputs and three-decimal levels |
| `ttek-bars.json` | 31 completed sessions with varying closes and volumes; computes the TTEK ATR rather than supplying it |
| `minutes.json` | Extended-hours price extremes that affect volume only, regular-session OHLC/VWAP, and an interval after the cutoff that must be ignored |
| `large-universe.json` | 5000 generated assets, 201 history bars each, 10000-bar pages and request bounds |

## Indicator values

For `ttek-bars.json`, the first fourteen true ranges alternate 2 and 1 (seed 1.5).
The next fifteen are 1, so ATR before the final completed bar is
`1 + 0.5 * (13/14)^15`. Its final true range is
`14 * ((1.2535 * 14 - 3.245) / 13) - 13 * (1 + 0.5 * (13/14)^15)`.
Today's range is 3.245, giving Wilder ATR14 = 1.2535. Prior volume at index i is
`900000 + 5000*i`; indices 1..30 average 977500.

The 200-session indicator test uses closes `10 + i/10`, alternating true ranges
2 and 4, and volumes `500000 + 1000*i`. Today's close is 30.2 and true range 2.
Its seed is 3; 93 pairs of updates have fixed point 80/27, so final ATR is
`80/27 + (3 - 80/27) * (13/14)^186`. SMA10/50/200 are
29.57 / 27.554 / 20.051, and prior 30-session average volume is 684500.

## Request bounds

With every asset passing the necessary prefilter and the first 20 caps qualifying:
1 asset request + 50 snapshot requests + 150 history pages = 201 Alpaca requests,
plus 22 Finnhub requests, or 86.51 seconds of healthy-provider pacing.
When only one in fifty passes: 54 Alpaca + 22 Finnhub, or 40.94 seconds.

The last-snapshot-batch failure fixture uses 1000 symbols and defers history until
the feed decision: 1 asset + 10 snapshots + 96 minute pages + 30 history pages =
137 Alpaca requests. With small caps dominating, at most 40 new profile lookups plus
two base Finnhub requests cost 88.67 seconds total pacing. The earlier 5000-symbol
run measured 681 requests / 257.31 seconds pacing; nightly has no test-tag selector,
so the expensive fallback case is not repeated in the normal tier. Daily shared cap
caches avoid repeated lookups; at the first uncached row after the budget,
`coverage.marketCapSkipped` counts the entire remaining suffix and ranking stops.
Later cache hits cannot bypass higher-ranked unverified rows. Cache writes after a
successful profile fetch are best-effort and log one warning on failure. Network/decoding time is additional; a five-minute source deadline returns
an empty result and the context error instead of publishing a partial computation.

## Daily-bar convention

Fallback OHLC and VWAP use only [09:30, actual NYSE close) New York minutes;
volume includes all minutes through the delay cutoff. Early-close days stop price
aggregation at 13:00. Historical dates use complete native daily bars. Minute-derived
VWAP remains marked `minute_aggregate` because minute and daily trade-condition
qualification can still differ. Source: https://docs.alpaca.markets/us/docs/market-data-faq.

## Split-day prefilter

The snapshot API has no split-adjustment parameter. Its previous daily close cannot
safely reject a split-day candidate against split-adjusted historical prices.
The preliminary pass therefore uses necessary same-day price/volume/VWAP or
open-to-close conditions; the shared final momentum predicate enforces +4% only
after split-adjusted history is available. This deliberately broadens the requested
raw-change prefilter while keeping the proven 5000-symbol request bounds.

## Pre-market hot list

`hot-list.json` pins up/down gaps, liquidity exclusion, duplicate precedence and the
top twelve unique pre-market movers. Historical 1Day bars with split adjustment
supply previous close and volume, so splits do not create artificial gaps. The
minute request explicitly covers 04:00 to the lesser of 09:30 and now minus 16
minutes; minute VWAP times volume sums dollar volume. Snapshot latestTrade includes
an extended-hours condition T example in the official reference; its timestamp
must fall in the pre-market window and be at least 15 minutes old, as the
delayed_sip snapshot feed specifies. Complete-minute volume retains the additional
one-minute safety margin. If snapshots reject delayed_sip, or their latest trade
is outside the window, the last complete minute close supplies the price. This
preserves the delay and pre-market window; it does not claim to include an
unfinished minute or every special-condition trade omitted by minute bars.

Sources: https://docs.alpaca.markets/us/reference/stocksnapshots-1 and
https://docs.alpaca.markets/us/reference/stockbars. SIP minute bars expose volume,
so the yesterday-dollar-volume ranking fallback is unnecessary.
