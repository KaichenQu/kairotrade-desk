// Package strategy validates and evaluates closed-bar, 30-minute strategy data.
// It performs no I/O and never places orders.
//
// Version 1 JSON has version:1, name, timeframe:"30m", source:{url,commit,path,
// author,license,copyright?}, params:{name:number|boolean},
// series:[{name,type,expr}], and
// optional long/short:{entry,exit} and risk:{atr,stop_multiplier,reward_risk,
// enabled?,relock_on_signal?}. Series type is "number" or "boolean".
// Current-bar series references
// must name earlier series; prev may name any series, including itself. Only
// current-bar dependency cycles are invalid: delayed feedback is causal.
// Names share one namespace; literals, operators and price names are reserved
// case-insensitively. Source fields may be empty; a nonempty source.url must start with https://. Duplicate JSON keys
// are decode errors at every object level.
//
// Expressions are number/boolean literals, names, or prefix arrays. Operators:
// + - * / > >= < <= == != and or not if prev ema sma rma rsi atr highest lowest
// na. Binary operators have two operands; not/na have one; if has three;
// prev has a name and literal offset 1..500. Indicators have source,length,
// except atr, which has only length (implicit OHLC, as in Pine). Lengths are
// positive integer literals or numeric integer params, capped at 1,000. There
// are at most 256 indicator calls per definition, 64 series, 200 nodes per
// expression, depth 32, and 64 KB of canonical JSON. Risk factors and boolean flags
// are literals or params, never bar-dependent expressions. Omit enabled for true.
// Missing sides never enter. Same-bar conflicting long/short entries prefer
// short (the source scripts submit it last). Opposite entries outrank rule exits.
// While already short, conflicting entries therefore drop the long signal.
// Same-direction orders never pyramid. relock_on_signal defaults false; when
// true and risk is enabled, a same-direction entry reissues levels from the
// unchanged fill price after the signal bar's own hit check. State immediately
// publishes this bracket for the next bar. EntryATR preserves the initial ATR;
// RiskATR, Stop and Target describe this bracket; Relocks counts applied updates.
// Disabled risk never relocks. Pending levels are signal-close estimates until fill.
//
// Decode retains schema problems for Validate; Validate reports every independent
// problem, structural Warmup and advisory Stable = Warmup + 4 times the longest
// ema/rma/rsi/atr length. Callers should not publish signals before Stable;
// Result carries both fields; Evaluate does not suppress early signals.
// Core v2 reports Warmup=16, Stable=216.
// History memory grows with series times input bars; the caller bounds bar count.
// Data-dependent na, conditional indicator calls, and unseeded feedback can stay undefined
// beyond warm-up. Boolean history before the first bar is false in Pine v6.
// Numeric na is null in Result.Series and nil in optional price/ATR fields.
// Evaluate fills signals at the next open; risk is active on the fill bar and
// subsequent bars, taking the stop when both levels are crossed.
// This conservative rule differs from TradingView's inferred intrabar path and from
// the source scripts' default delayed creation of strategy.exit brackets.
// Non-finite risk arithmetic is an evaluation error, never an absent bracket.
package strategy
