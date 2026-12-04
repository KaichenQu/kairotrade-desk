package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"kairotrade/internal/llm"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const manualSignalFileLimit = 256
const signalContextBars = 307
const signalSessionBars = 78

type signalSession struct{ complete, final, hole bool }

var monthRE = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)
var dayRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
var exchangeRE = regexp.MustCompile(`^[A-Za-z0-9_]{1,24}$`)

func (s *Service) history(ctx context.Context, symbol, exchange, interval string, count int) (M, error) {
	return s.market.SignalBars(ctx, symbol, exchange, interval, count)
}
func (s *Service) scan(ctx context.Context, symbol, exchange, day string) ([]any, bool, signalSession, error) {
	snapshot, e := s.history(ctx, symbol, exchange, "5m", signalContextBars+signalSessionBars-1)
	bars := core.Array(snapshot["bars"])
	observedAt, _ := time.Parse(time.RFC3339, core.String(snapshot["fetchedAt"]))
	if e != nil {
		return nil, false, signalSession{}, e
	}
	out := []any{}
	if len(bars) == 0 {
		return out, false, signalSession{}, nil
	}
	type chunk struct{ start, last int }
	chunks := []chunk{}
	indices := []int{}
	for i, raw := range bars {
		stamp, ok := dateValue(core.Object(raw)["time"])
		if !ok {
			continue
		}
		local := time.Unix(int64(stamp), 0).In(pacific())
		minutes := local.Hour()*60 + local.Minute()
		if local.Format("2006-01-02") == day && minutes >= 390 && minutes < 780 {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return out, false, signalSession{}, nil
	}
	// The anchored prefix keeps every closed chunk independent of later rolling windows.
	start := max(0, indices[0]-signalContextBars+1)
	bars = bars[start:]
	for i := range indices {
		indices[i] -= start
	}
	for i := 0; i < len(indices); i += 6 {
		end := i + 5
		if end >= len(indices) {
			end = len(indices) - 1
		}
		chunks = append(chunks, chunk{indices[i], indices[end]})
	}
	asset, _ := promptFiles.ReadFile("prompts/intraday.txt")
	system := s.signalKnowledge + "\n" + string(asset) + "\n" + answerLanguage(core.ContextLanguage(ctx))
	seen := map[string]bool{}
	for _, group := range chunks {
		if ctx.Err() != nil {
			return nil, false, signalSession{}, ctx.Err()
		}
		lines := []string{}
		for i, raw := range bars[:group.last+1] {
			b := core.Object(raw)
			stamp, ok := dateValue(b["time"])
			if !ok {
				return nil, false, signalSession{}, errors.New("invalid source timestamp")
			}
			date := time.Unix(int64(stamp), 0).In(pacific()).Format("2006-01-02 15:04") + " PT"
			lines = append(lines, fmt.Sprintf("Bar %d: %s O=%v H=%v L=%v C=%v", i, date, b["open"], b["high"], b["low"], b["close"]))
		}
		user := strings.Join(lines, "\n") + fmt.Sprintf("\n\nEvaluate ONLY bars index %d..%d. The newest visible bar is index %d (\"now\"); you have NO data after it.", group.start, group.last, group.last)
		load := func(ctx context.Context) (M, error) {
			parsed, _, err := s.model.CompleteJSON(ctx, system, []any{M{"role": "user", "content": user}})
			if llm.Retryable(err) {
				parsed, _, err = s.model.CompleteJSON(ctx, system, []any{M{"role": "user", "content": user}})
			}
			if err != nil {
				return nil, err
			}
			signals, ok := parsed["signals"].([]any)
			if !ok {
				return nil, errors.New("invalid signal response")
			}
			usable := len(signals) == 0
			for _, raw := range signals {
				signal := core.Object(raw)
				index, ok := numeric(signal["bar"])
				kind := core.String(signal["type"])
				usable = usable || ok && index == float64(int(index)) && int(index) >= group.start && int(index) <= group.last && (kind == "buy" || kind == "sell")
			}
			if !usable {
				return nil, errors.New("invalid signal response")
			}
			return parsed, nil
		}
		// Only fixed knowledge and public OHLC enter this prompt; request text and personal credentials do not.
		stamp, _ := dateValue(core.Object(bars[group.last])["time"])
		closed := group.last-group.start == 5 && time.Unix(int64(stamp), 0).Add(5*time.Minute).Compare(observedAt) <= 0
		var parsed M
		var err error
		if closed {
			digest := sha256.Sum256([]byte(encode([]any{system, user})))
			key := fmt.Sprintf("public:intraday-signal:v2:%s:%s:%s:%x", strings.ToUpper(exchange), strings.ToUpper(symbol), s.model.Model(), digest)
			cached, cacheErr := core.Remember(ctx, s.app.Cache, key, core.CacheOptions{TTL: 7 * 24 * time.Hour, LockTTL: 2 * time.Minute}, load)
			parsed, err = cached.Value, cacheErr
		} else {
			parsed, err = load(ctx)
		}
		if err != nil {
			return nil, false, signalSession{}, err
		}
		for _, item := range core.Array(parsed["signals"]) {
			signal := core.Object(item)
			index, ok := numeric(signal["bar"])
			i := int(index)
			kind := core.String(signal["type"])
			if !ok || float64(i) != index || i < group.start || i > group.last || (kind != "buy" && kind != "sell") {
				continue
			}
			timestamp := core.Object(bars[i])["time"]
			key := core.String(timestamp) + kind
			if seen[key] {
				continue
			}
			seen[key] = true
			reason := []rune(core.String(signal["reason"]))
			if len(reason) > 60 {
				reason = reason[:60]
			}
			out = append(out, M{"time": timestamp, "type": kind, "reason": string(reason)})
		}
	}
	allClosed, hole := true, false
	for i, index := range indices {
		stamp, _ := dateValue(core.Object(bars[index])["time"])
		local := time.Unix(int64(stamp), 0).In(pacific())
		allClosed = allClosed && !observedAt.Before(local.Add(5*time.Minute))
		hole = hole || local.Hour()*60+local.Minute() != 390+i*5
	}
	complete := len(indices) == signalSessionBars && !hole && allClosed
	date, _ := time.ParseInLocation("2006-01-02", day, pacific())
	closeAt := time.Date(date.Year(), date.Month(), date.Day(), 13, 0, 0, 0, pacific())
	final := allClosed && (complete || !observedAt.Before(closeAt.Add(5*time.Minute)))
	return out, len(chunks) > 0, signalSession{complete: complete, final: final, hole: hole}, nil
}

var pacificLocation = func() *time.Location {
	zone, e := time.LoadLocation("America/Los_Angeles")
	if e != nil {
		panic("Pacific timezone unavailable")
	}
	return zone
}()

func pacific() *time.Location { return pacificLocation }
func validateSignal(symbol, exchange, period string, intraday bool) bool {
	if !researchSymbol.MatchString(strings.ToUpper(symbol)) || !exchangeRE.MatchString(exchange) {
		return false
	}
	if intraday {
		if !dayRE.MatchString(period) {
			return false
		}
		_, e := time.Parse("2006-01-02", period)
		return e == nil && period <= time.Now().In(pacific()).Format("2006-01-02")
	}
	return monthRE.MatchString(period)
}
func (s *Service) monthlySignals(w http.ResponseWriter, r *http.Request)  { s.getSignals(w, r, false) }
func (s *Service) intradaySignals(w http.ResponseWriter, r *http.Request) { s.getSignals(w, r, true) }
func (s *Service) getSignals(w http.ResponseWriter, r *http.Request, intraday bool) {
	r = core.WithRequestLanguage(r, "")
	if intraday && core.UserFrom(r.Context()).ID == "" {
		core.JSON(w, http.StatusUnauthorized, M{"error": core.RequestLanguage(r).Text("请先登录。", "Please sign in.")})
		return
	}
	q := r.URL.Query()
	symbol, exchange := q.Get("symbol"), q.Get("exchange")
	periodKey := "month"
	if intraday {
		periodKey = "day"
	}
	period := q.Get(periodKey)
	if intraday {
		symbol, exchange = strings.ToUpper(symbol), strings.ToUpper(exchange)
	}
	if !validateSignal(symbol, exchange, period, intraday) {
		lang := core.RequestLanguage(r)
		message := lang.Text("请输入标的、交易所和月份。", "Choose a ticker, exchange, and month.")
		if intraday {
			message = lang.Text("请输入标的、交易所和交易日。", "Choose a ticker, exchange, and trading day.")
		}
		if _, err := time.Parse("2006-01-02", period); intraday && err == nil && period > time.Now().In(pacific()).Format("2006-01-02") {
			message = core.RequestLanguage(r).Text("日内信号只支持今天或过去的交易日。", "Intraday signals are available for today and previous trading days.")
		}
		core.JSON(w, 400, M{"error": message})
		return
	}
	key := safeFile(period) + "-" + safeFile(symbol) + "-" + safeFile(exchange)
	if !intraday {
		result := M{"month": period, "symbol": symbol, "exchange": exchange, "signals": []any{}}
		if uid := core.UserFrom(r.Context()).ID; uid != "" {
			s.diskMu.Lock()
			manual := readFile(s.manualSignalPath(uid, key))
			s.diskMu.Unlock()
			result["signals"] = append([]any{}, core.Array(manual["signals"])...)
		}
		core.JSON(w, 200, result)
		return
	}
	if s.app.Get("DEEPSEEK_API_KEY", "") == "" || !strings.Contains(symbol, "!") {
		core.JSON(w, 200, M{"signals": []any{}})
		return
	}
	if s.knowledgeErr != nil {
		core.JSON(w, 503, M{"signals": []any{}, "error": true})
		return
	}
	folder := "intraday-signals-v2"
	if core.RequestLanguage(r) != core.Chinese {
		folder += "-en"
	}
	path := s.cacheFile(folder, key)
	now := time.Now().In(pacific())
	settled := period < now.Format("2006-01-02") || now.Hour()*60+now.Minute() >= 780
	if settled {
		if hit := readFile(path); signalDiskFresh(hit, now) {
			core.JSON(w, 200, hit)
			return
		}
	}
	value, e, _ := s.flights.Do(r.Context(), folder+":"+key, func() (any, error) {
		if settled {
			if hit := readFile(path); signalDiskFresh(hit, now) {
				return hit, nil
			}
		}
		lease, err := s.beginFixed(r.Context())
		if err != nil {
			return nil, err
		}
		defer lease.Release()
		signals, called, session, e := s.scan(r.Context(), symbol, exchange, period)
		if e != nil {
			return nil, e
		}
		result := M{periodKey: period, "symbol": symbol, "exchange": exchange, "generatedAt": nowISO(), "signals": signals, "complete": session.complete}
		if settled && !session.complete {
			result["partial"] = true
		}
		if !called {
			return result, nil
		}
		if _, err := lease.Complete(lease.Maximum()); err != nil {
			return nil, errors.New("credit settlement is pending")
		}
		s.diskMu.Lock()
		if settled && session.final {
			if session.hole {
				result["rereadAfter"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
			}
			if e := writeFile(path, result); e != nil {
				s.diskMu.Unlock()
				return nil, e
			}
		}
		s.diskMu.Unlock()
		return result, nil
	})
	if e != nil {
		if writeQuotaError(w, core.RequestLanguage(r), e) {
			return
		}
		if r.Context().Err() == nil {
			core.JSON(w, 200, M{"signals": []any{}, "error": true})
		}
		return
	}
	core.JSON(w, 200, value)
}

func signalDiskFresh(value M, now time.Time) bool {
	if value == nil {
		return false
	}
	if raw := core.String(value["rereadAfter"]); raw != "" {
		at, err := time.Parse(time.RFC3339, raw)
		return err == nil && now.Before(at)
	}
	return true
}

func (s *Service) manualSignalPath(uid, key string) string {
	owner := sha256.Sum256([]byte(uid))
	return s.cacheFile("manual-signals", fmt.Sprintf("%x-%s", owner, key))
}

func (s *Service) recordSignal(w http.ResponseWriter, r *http.Request) {
	uid := core.UserFrom(r.Context()).ID
	if uid == "" {
		core.JSON(w, 401, M{"error": core.RequestLanguage(r).Text("请先登录。", "Please sign in.")})
		return
	}
	body, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(body["lang"]))
	symbol, exchange, month := core.String(body["symbol"]), core.String(body["exchange"]), core.String(body["month"])
	kind, timestamp := core.String(body["type"]), core.String(body["time"])
	_, timeOK := dateValue(timestamp)
	if e != nil || !validateSignal(symbol, exchange, month, false) || !timeOK || (kind != "buy" && kind != "sell") {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请输入标的、交易所、月份、时间和买卖方向。", "Choose a ticker, exchange, month, time, and trade side.")})
		return
	}
	if strings.Contains(symbol, "!") {
		core.JSON(w, 200, M{"signals": []any{}})
		return
	}
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	path := s.manualSignalPath(uid, safeFile(month)+"-"+safeFile(symbol)+"-"+safeFile(exchange))
	data := readFile(path)
	if data == nil {
		data = M{"month": month, "symbol": symbol, "exchange": exchange, "signals": []any{}}
	}
	signals := core.Array(data["signals"])
	for _, raw := range signals {
		signal := core.Object(raw)
		if signal["time"] == timestamp && signal["type"] == kind {
			core.JSON(w, 200, data)
			return
		}
	}
	reason := []rune(core.String(body["reason"]))
	if len(reason) > 60 {
		reason = reason[:60]
	}
	data["signals"] = append(signals, M{"time": timestamp, "type": kind, "reason": string(reason), "manual": true})
	data["generatedAt"] = nowISO()
	encoded, err := json.Marshal(data)
	if err != nil {
		core.JSON(w, 500, M{"error": core.RequestLanguage(r).Text("信号保存失败。", "Could not save the signal.")})
		return
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil && !os.IsNotExist(err) {
		core.JSON(w, 500, M{"error": core.RequestLanguage(r).Text("信号目录暂不可用。", "The signal list is temporarily unavailable.")})
		return
	}
	owner := sha256.Sum256([]byte(uid))
	prefix := fmt.Sprintf("%x-", owner)
	count, total, previous := 0, int64(0), int64(0)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			core.JSON(w, 500, M{"error": core.RequestLanguage(r).Text("信号目录暂不可用。", "The signal list is temporarily unavailable.")})
			return
		}
		if !info.Mode().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		total += info.Size()
		if strings.HasPrefix(entry.Name(), prefix) {
			count++
		}
		if entry.Name() == filepath.Base(path) {
			previous = info.Size()
		}
	}
	_, statErr := os.Lstat(path)
	if len(encoded) > 64<<10 || total-previous+int64(len(encoded)) > 64<<20 || os.IsNotExist(statErr) && count >= manualSignalFileLimit {
		core.JSON(w, 429, M{"error": core.RequestLanguage(r).Text("手动信号存储已达上限，请先整理已有记录。", "Remove an existing manual signal before adding another."), "code": "MANUAL_SIGNAL_LIMIT"})
		return
	}
	if e := writeFile(path, data); e != nil {
		core.JSON(w, 500, M{"error": core.RequestLanguage(r).Text("信号保存失败。", "Could not save the signal.")})
		return
	}
	core.JSON(w, 200, data)
}
