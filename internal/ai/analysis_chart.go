package ai

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"kairotrade/internal/core"
)

func numeric(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	case json.Number:
		var e error
		f, e = n.Float64()
		if e != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}
func dateValue(raw any) (float64, bool) {
	if n, ok := numeric(raw); ok {
		return n, math.Abs(n*1000) <= 8.64e15
	}
	if text, ok := raw.(string); ok {
		for _, format := range []string{time.RFC3339Nano, "2006-01-02", "2006-01-02 15:04:05"} {
			if d, e := time.Parse(format, text); e == nil {
				return float64(d.UnixMilli()) / 1000, true
			}
		}
	}
	return 0, false
}
func isoSeconds(stamp float64) string {
	return time.UnixMilli(int64(stamp * 1000)).UTC().Format("2006-01-02T15:04:05.000Z")
}
func validDate(raw any) any {
	if text, ok := raw.(string); ok {
		if n, yes := dateValue(text); yes {
			return isoSeconds(n)
		}
	}
	return nil
}
func BuildAnalysisChart(raw any, symbol, interval string, provenance M, lang core.Language) M {
	bars := core.Array(raw)
	if len(bars) == 0 || len(bars) > 500 || (provenance["id"] != "yahoo" && provenance["id"] != "client-ohlc") {
		return nil
	}
	normalized := []any{}
	previous := math.Inf(-1)
	min, max := math.Inf(1), math.Inf(-1)
	for _, v := range bars {
		b := core.Object(v)
		t := b["time"]
		if t == nil {
			t = b["t"]
		}
		stamp, good := dateValue(t)
		stamp = math.Floor(stamp)
		o, a := numeric(b["open"])
		h, c := numeric(b["high"])
		l, d := numeric(b["low"])
		cl, e := numeric(b["close"])
		if !good || !a || !c || !d || !e || math.Abs(o) > 9007199254740991 || math.Abs(h) > 9007199254740991 || math.Abs(l) > 9007199254740991 || math.Abs(cl) > 9007199254740991 || h < l || h < math.Max(o, cl) || l > math.Min(o, cl) || stamp <= previous {
			return nil
		}
		previous = stamp
		var volume any
		if n, ok := numeric(b["volume"]); ok && n >= 0 {
			volume = n
		}
		normalized = append(normalized, M{"t": stamp, "open": o, "high": h, "low": l, "close": cl, "volume": volume})
		min = math.Min(min, l)
		max = math.Max(max, h)
	}
	levels := []any{}
	if len(normalized) >= 22 {
		high, low := math.Inf(-1), math.Inf(1)
		for _, raw := range normalized[len(normalized)-22 : len(normalized)-2] {
			b := core.Object(raw)
			high = math.Max(high, core.Number(b["high"]))
			low = math.Min(low, core.Number(b["low"]))
		}
		if high > low {
			levels = append(levels, M{"id": "reference-high", "label": lang.Text("参考上沿", "Reference high"), "price": high, "kind": "reference", "basis": "prior20_high"}, M{"id": "reference-low", "label": lang.Text("参考下沿", "Reference low"), "price": low, "kind": "reference", "basis": "prior20_low"})
		}
	}
	isYahoo := provenance["id"] == "yahoo"
	label := lang.Text("用户提供的 OHLC", "User-supplied OHLC")
	var delayed any
	var fetched any
	asOf := validDate(provenance["asOf"])
	if isYahoo {
		label = lang.Text("日线", "Daily bars")
		delayed = true
		fetched = validDate(provenance["fetchedAt"])
	} else if asOf == nil {
		asOf = isoSeconds(previous)
	}
	p := M{"id": provenance["id"], "label": label, "asOf": asOf, "fetchedAt": fetched, "delayed": delayed, "verified": isYahoo && boolean(provenance["verified"])}
	symbol = strings.TrimSpace(symbol)
	if len(symbol) > 40 {
		symbol = symbol[:40]
	}
	var ticker any
	if symbol != "" {
		ticker = symbol
	}
	if interval == "" {
		interval = "1d"
	}
	if len(interval) > 12 {
		interval = interval[:12]
	}
	return M{"version": 1, "type": "ohlc", "symbol": ticker, "interval": interval, "bars": normalized, "levels": levels, "scale": M{"x": "time", "y": "linear", "startTime": core.Object(normalized[0])["t"], "endTime": previous, "minPrice": min, "maxPrice": max}, "provisional": true, "provenance": p}
}
func indexed(raw any, i int) any {
	a := core.Array(raw)
	if i >= 0 && i < len(a) {
		return a[i]
	}
	return nil
}
