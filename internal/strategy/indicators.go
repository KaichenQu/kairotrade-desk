package strategy

import "math"

// Pine v6 reference entries verified for the seed and missing-value rules:
// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.ema
// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.rma
// EMA seeds with the first non-na source; RMA seeds with length non-na sources'
// SMA, then uses alpha=1/length. Missing samples hold the previous output.
type average struct {
	count      int
	sum, value float64
	seeded     bool
}

func (s *average) next(x float64, length int, ema bool) float64 {
	if math.IsNaN(x) {
		if s.seeded {
			return s.value
		}
		return math.NaN()
	}
	if !s.seeded {
		if ema {
			s.value = x
			s.seeded = true
			return x
		}
		s.sum += x
		s.count++
		if s.count < length {
			return math.NaN()
		}
		s.value = s.sum / float64(length)
		s.seeded = true
		return s.value
	}
	alpha := 1 / float64(length)
	if ema {
		alpha = 2 / float64(length+1)
	}
	s.value = float64(alpha*x) + float64((1-alpha)*s.value)
	return s.value
}

// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.sma
// SMA needs length non-na observations, ignoring holes. Highest/lowest instead
// use the last length bars, ignore na inside that window, and work on partial
// initial windows (na only when the whole available window is na):
// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.highest
// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.lowest
// The deque preallocates its validated length, capped at 1,000 elements.
type extreme struct {
	index int
	value float64
}
type window struct {
	samples           []float64
	cursor            int
	sum               float64
	deque             []extreme
	head, count, tick int
	comparisons       uint64 // Index/value comparisons, used to guard amortized work.
}

func (w *window) next(x float64, length int, op string) float64 {
	if op != "sma" {
		return w.extremum(x, length, op == "highest")
	}
	if math.IsNaN(x) {
		if len(w.samples) < length {
			return math.NaN()
		}
		return w.sum / float64(length)
	}
	if len(w.samples) < length {
		w.samples = append(w.samples, x)
		w.sum += x
	} else {
		w.sum -= w.samples[w.cursor]
		w.sum += x
		w.samples[w.cursor] = x
		w.cursor = (w.cursor + 1) % length
	}
	if len(w.samples) < length {
		return math.NaN()
	}
	return w.sum / float64(length)
}

// Each observation enters and leaves this monotonic ring deque at most once.
// Missing samples advance time and expire old values, but never enter the deque.
func (w *window) extremum(x float64, length int, highest bool) float64 {
	if w.deque == nil {
		w.deque = make([]extreme, length)
	}
	index := w.tick
	w.tick++
	for w.count > 0 {
		w.comparisons++
		if w.deque[w.head].index > index-length {
			break
		}
		w.head = (w.head + 1) % length
		w.count--
	}
	if !math.IsNaN(x) {
		for w.count > 0 {
			w.comparisons++
			tail := (w.head + w.count - 1) % length
			last := w.deque[tail].value
			if (highest && last > x) || (!highest && last < x) {
				break
			}
			w.count--
		}
		w.deque[(w.head+w.count)%length] = extreme{index, x}
		w.count++
	}
	if w.count == 0 {
		return math.NaN()
	}
	return w.deque[w.head].value
}

// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.rsi
// RSI is the ratio of RMAs of upward/downward changes. Ignore na sources;
// the first valid source cannot supply a change. All-flat RSI is na (0/0),
// rising-only is 100, falling-only is 0.
type relativeStrength struct {
	last     float64
	seen     bool
	up, down average
	value    float64
}

func (s *relativeStrength) next(x float64, length int) float64 {
	if math.IsNaN(x) {
		if s.seen {
			return s.value
		}
		return math.NaN()
	}
	if !s.seen {
		s.seen = true
		s.last = x
		s.value = math.NaN()
		return s.value
	}
	delta := x - s.last
	s.last = x
	up := s.up.next(math.Max(delta, 0), length, false)
	down := s.down.next(math.Max(-delta, 0), length, false)
	switch {
	case math.IsNaN(up) || math.IsNaN(down) || up == 0 && down == 0:
		s.value = math.NaN()
	case down == 0:
		s.value = 100
	default:
		s.value = 100 - 100/(1+up/down)
	}
	return s.value
}

// https://www.tradingview.com/pine-script-reference/v6/#fun_ta.atr
// ATR is RMA(true range); the first bar uses high-low (ta.tr(true)).
func trueRange(b Bar, previous *Bar) float64 {
	if previous == nil {
		return b.High - b.Low
	}
	return math.Max(b.High-b.Low, math.Max(math.Abs(b.High-previous.Close), math.Abs(b.Low-previous.Close)))
}
