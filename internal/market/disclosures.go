package market

import (
	"context"
	"errors"
	"kairotrade/internal/core"
	"maps"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var datasets = map[string]struct {
	label core.Bilingual
	url   string
}{
	"congress":    {core.Copy("国会交易", "Congressional trades"), "https://www.quiverquant.com/congresstrading/"},
	"insiders":    {core.Copy("内部人交易", "Insider trades"), "https://www.quiverquant.com/insiders/"},
	"offexchange": {core.Copy("场外成交", "Off-exchange volume"), "https://www.quiverquant.com/darkpool/"},
}
var tickerRE = regexp.MustCompile(`^[A-Z][A-Z0-9.-]{0,14}$`)
var dateRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(?:T|$)`)
var purchaseRE = regexp.MustCompile(`(?i)^purchase(?:\s|$)`)
var saleRE = regexp.MustCompile(`(?i)^sale(?:\s|$)`)

const retention = 7 * 24 * time.Hour

func text(v any, max int) string {
	s := strings.TrimSpace(str(v))
	r := []rune(s)
	if len(r) > max {
		s = string(r[:max])
	}
	return s
}
func positive(v any) any {
	n, ok := number(v)
	if ok && n >= 0 {
		return n
	}
	return nil
}
func dateValue(v any) any {
	s := text(v, 50)
	if !dateRE.MatchString(s) {
		return nil
	}
	day, e := time.Parse("2006-01-02", s[:10])
	if e != nil || day.Format("2006-01-02") != s[:10] {
		return nil
	}
	if len(s) > 10 && !validISO(s) {
		return nil
	}
	return s
}
func normalizeRows(input []any, dataset, symbol string) []any {
	out := []any{}
	seen := map[string]bool{}
	if len(input) > 10000 {
		input = input[:10000]
	}
	for _, item := range input {
		m := obj(item)
		if m == nil {
			continue
		}
		ticker := strings.ToUpper(text(m["Ticker"], 15))
		actor := text(m["Name"], 200)
		rawAction := text(m["TransactionCode"], 80)
		role := text(m["officerTitle"], 100)
		transaction, disclosure := m["Date"], m["fileDate"]
		if dataset == "congress" {
			actor = text(m["Representative"], 200)
			rawAction = text(m["Transaction"], 80)
			role = text(m["House"], 100)
			transaction, disclosure = m["TransactionDate"], m["ReportDate"]
		}
		if !tickerRE.MatchString(ticker) || (dataset != "offexchange" && actor == "") || (symbol != "" && ticker != symbol) || (dataset == "insiders" && rawAction != "P" && rawAction != "S") {
			continue
		}
		action := "other"
		if dataset == "insiders" {
			if rawAction == "P" {
				action = "buy"
			} else {
				action = "sell"
			}
		} else if purchaseRE.MatchString(rawAction) {
			action = "buy"
		} else if saleRE.MatchString(rawAction) {
			action = "sell"
		}
		row := M{"ticker": ticker, "actor": actor, "action": action, "rawAction": rawAction, "role": role, "transactionDate": dateValue(transaction), "disclosureDate": dateValue(disclosure), "amountRange": nil, "shares": nil, "pricePerShare": nil, "offexchangeShortVolume": nil, "offexchangeTotalVolume": nil, "shortVolumePercent": nil, "sourceUrl": datasets[dataset].url}
		if dataset == "congress" {
			if t := text(m["Range"], 80); t != "" {
				row["amountRange"] = t
			}
		}
		if dataset == "insiders" {
			row["shares"], row["pricePerShare"] = positive(m["Shares"]), positive(m["PricePerShare"])
		}
		if dataset == "offexchange" {
			row["disclosureDate"] = nil
			short, total := positive(m["OTC_Short"]), positive(m["OTC_Total"])
			row["offexchangeShortVolume"], row["offexchangeTotalVolume"] = short, total
			if short != nil && total != nil && n(total) > 0 && n(short) <= n(total) {
				row["shortVolumePercent"] = n(short) / n(total) * 100
			}
		}
		if v := text(m["disclosureTimeLabel"], 200); v != "" {
			row["disclosureTimeLabel"] = v
		}
		if v := text(m["sourcePeriod"], 200); v != "" {
			row["sourcePeriod"] = v
		}
		id := hash([]any{row, m["sourceRecordId"]})[:24]
		if seen[id] {
			continue
		}
		seen[id] = true
		row["id"] = id
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := obj(out[i]), obj(out[j])
		ad, bd := str(a["disclosureDate"]), str(b["disclosureDate"])
		if ad == "" {
			ad = str(a["transactionDate"])
		}
		if bd == "" {
			bd = str(b["transactionDate"])
		}
		return ad > bd
	})
	return out
}

type disclosureInput struct {
	dataset, symbol string
	refresh         bool
	lang            string
}
type disclosureLoad struct {
	saved, state M
	code         string
	cached       bool
	next         int64
}

func disclosureTTL(_ string) time.Duration { return 12 * time.Hour }

const disclosureRefreshCooldown = 30 * time.Minute

var disclosureMessages = map[string]core.Bilingual{
	"SOURCE_TIMEOUT":         core.Copy("公开页面响应超时，请稍后再试。", "The source took too long to respond. Please try again later."),
	"SOURCE_ACCESS_REQUIRED": core.Copy("公开页面限制访问，采集已暂停至少 6 小时。", "The public page requires access. Check back in at least six hours."),
	"SOURCE_RATE_LIMITED":    core.Copy("来源限制请求频率，采集已暂停至少 1 小时。", "The source is limiting requests. Check back in at least one hour."),
	"SOURCE_SCHEMA_CHANGED":  core.Copy("公开页面结构已变化，暂时无法读取。", "The source page changed and is temporarily unavailable."),
	"SOURCE_TOO_LARGE":       core.Copy("公开页面超过采集大小限制，暂时无法读取。", "The source page is too large to read."),
	"SOURCE_UNAVAILABLE":     core.Copy("暂时无法读取公开页面，请稍后再试。", "The source page is temporarily unavailable. Please try again later."),
	"SOURCE_COOLDOWN":        core.Copy("请稍后再试。", "Please try again shortly."),
	"SOURCE_BUSY":            core.Copy("数据正在更新，请稍后再试。", "Data is being updated. Check back shortly."),
	"CACHE_UNAVAILABLE":      core.Copy("数据暂时不可用，请稍后再试。", "Data is temporarily unavailable. Please try again later."),
}

func (s *Service) cachedMap(ctx context.Context, key string) M {
	var v M
	_, _ = s.store().Get(ctx, key, &v)
	return v
}
func dataKey(dataset string) string  { return "quiver:public:v2:data:" + dataset }
func stateKey(dataset string) string { return "quiver:public:v2:state:" + dataset }

const hostKey = "quiver:public:v2:host-cooldown"

func (s *Service) loadDisclosure(ctx context.Context, dataset string) disclosureLoad {
	result, err, _ := s.disclosureFlights.Do(ctx, dataset, func() (disclosureLoad, error) { return s.fetchDisclosure(ctx, dataset), nil })
	if err != nil {
		return disclosureLoad{code: "SOURCE_TIMEOUT"}
	}
	return result
}
func (s *Service) fetchDisclosure(ctx context.Context, dataset string) (out disclosureLoad) {
	out.saved = s.cachedMap(ctx, dataKey(dataset))
	out.state = s.cachedMap(ctx, stateKey(dataset))
	if out.state == nil {
		out.state = M{}
	}
	token, acquired, e := s.store().Acquire(ctx, "quiver:load:"+dataset, 50*time.Second)
	if e != nil {
		out.code = "CACHE_UNAVAILABLE"
		return
	}
	if !acquired {
		out.code = "SOURCE_BUSY"
		out.next = s.now().Add(10 * time.Second).UnixMilli()
		return
	}
	defer s.store().Release(context.WithoutCancel(ctx), "quiver:load:"+dataset, token)
	out.saved = s.cachedMap(ctx, dataKey(dataset))
	out.state = s.cachedMap(ctx, stateKey(dataset))
	if out.state == nil {
		out.state = M{}
	}
	now := s.now().UnixMilli()
	ttl := disclosureRefreshCooldown
	if out.saved != nil && now-int64(n(out.saved["at"])) < ttl.Milliseconds() && str(out.state["code"]) == "" {
		out.cached = true
		return
	}
	host := s.cachedMap(ctx, hostKey)
	if n(host["nextAttemptAt"]) > float64(now) {
		out.state = host
		out.code = str(host["code"])
		return
	}
	if n(out.state["nextAttemptAt"]) > float64(now) {
		out.code = str(out.state["code"])
		if out.code == "" {
			out.code = "SOURCE_COOLDOWN"
		}
		return
	}
	_, slot, e := s.store().Acquire(ctx, "quiver:host:request", time.Minute)
	if e != nil {
		out.code = "CACHE_UNAVAILABLE"
		return
	}
	if !slot {
		out.code = "SOURCE_COOLDOWN"
		out.next = s.now().Add(time.Minute).UnixMilli()
		return
	}
	out.state["nextAttemptAt"] = now + ttl.Milliseconds()
	if e = s.store().Set(ctx, stateKey(dataset), out.state, retention); e != nil {
		out.code = "CACHE_UNAVAILABLE"
		return
	}
	requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	request, e := http.NewRequestWithContext(requestCtx, http.MethodGet, datasets[dataset].url, nil)
	if e != nil {
		out.code = "SOURCE_UNAVAILABLE"
		return
	}
	request.Header.Set("Accept", "text/html")
	request.Header.Set("User-Agent", "KairoTradeDesk/1.0 (public-page research)")
	if out.saved != nil {
		if tag := str(out.state["etag"]); tag != "" {
			request.Header.Set("If-None-Match", tag)
		}
		if modified := str(out.state["lastModified"]); modified != "" {
			request.Header.Set("If-Modified-Since", modified)
		}
	}
	client := *s.app.Client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	response, e := client.Do(request)
	code := ""
	retry := time.Duration(0)
	if e != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.Canceled) {
			code = "SOURCE_TIMEOUT"
		} else {
			code = "SOURCE_UNAVAILABLE"
		}
	} else {
		defer response.Body.Close()
		if raw := response.Header.Get("Retry-After"); raw != "" {
			if seconds, e := strconv.ParseFloat(raw, 64); e == nil && !math.IsInf(seconds, 0) && seconds >= 0 {
				retry = time.Duration(math.Min(seconds, float64((365*24*time.Hour)/time.Second))) * time.Second
			} else if date, e := http.ParseTime(raw); e == nil && date.After(s.now()) {
				retry = date.Sub(s.now())
			}
		}
		switch {
		case response.StatusCode == 304 && out.saved != nil:
			out.saved["at"], out.saved["validatedAt"] = s.now().UnixMilli(), iso(s.now())
			out.cached = true
		case response.StatusCode == 401 || response.StatusCode == 403:
			code = "SOURCE_ACCESS_REQUIRED"
		case response.StatusCode == 429:
			code = "SOURCE_RATE_LIMITED"
		case response.StatusCode < 200 || response.StatusCode >= 300:
			code = "SOURCE_UNAVAILABLE"
		case response.ContentLength > maxHTMLBytes:
			code = "SOURCE_TOO_LARGE"
		default:
			raw, readErr := readLimited(response.Body, maxHTMLBytes)
			if readErr != nil {
				if requestCtx.Err() != nil {
					code = "SOURCE_TIMEOUT"
				} else if readErr.Error() == "SOURCE_TOO_LARGE" {
					code = "SOURCE_TOO_LARGE"
				} else {
					code = "SOURCE_UNAVAILABLE"
				}
			} else {
				parsed, parseErr := parsePublicPage(string(raw), dataset)
				if parseErr != nil {
					code = parseErr.Error()
				} else {
					out.saved = M{"rows": normalizeRows(parsed.Records, dataset, ""), "sourceRows": parsed.SourceRows, "periodLabel": nil, "fetchedAt": iso(s.now()), "validatedAt": iso(s.now()), "at": s.now().UnixMilli()}
					if parsed.PeriodLabel != "" {
						out.saved["periodLabel"] = parsed.PeriodLabel
					}
				}
			}
		}
	}
	if code == "" {
		etag, modified := "", ""
		if response != nil {
			etag, modified = response.Header.Get("ETag"), response.Header.Get("Last-Modified")
			if response.StatusCode == 304 {
				if etag == "" {
					etag = str(out.state["etag"])
				}
				if modified == "" {
					modified = str(out.state["lastModified"])
				}
			}
		}
		out.state = M{"failures": 0, "nextAttemptAt": s.now().Add(ttl).UnixMilli(), "etag": nil, "lastModified": nil}
		if etag != "" {
			out.state["etag"] = etag
		}
		if modified != "" {
			out.state["lastModified"] = modified
		}
		if s.store().Set(ctx, dataKey(dataset), out.saved, retention) != nil || s.store().Set(ctx, stateKey(dataset), out.state, retention) != nil {
			out.code = "CACHE_UNAVAILABLE"
		}
		return
	}
	failures := int(n(out.state["failures"])) + 1
	if failures > 8 {
		failures = 8
	}
	delay := time.Duration(math.Min(300*math.Pow(2, float64(failures-1)), 3600)) * time.Second
	if code == "SOURCE_ACCESS_REQUIRED" {
		delay = 6 * time.Hour
	} else if code == "SOURCE_RATE_LIMITED" {
		delay = time.Hour
	}
	if retry > delay {
		delay = retry
	}
	out.state["failures"], out.state["code"], out.state["nextAttemptAt"] = failures, code, s.now().Add(delay).UnixMilli()
	if code == "SOURCE_ACCESS_REQUIRED" || code == "SOURCE_RATE_LIMITED" {
		if s.store().Set(ctx, hostKey, M{"code": code, "nextAttemptAt": out.state["nextAttemptAt"]}, delay) != nil {
			out.code = "CACHE_UNAVAILABLE"
			return
		}
	}
	retain := retention
	if delay > retain {
		retain = delay
	}
	if s.store().Set(ctx, stateKey(dataset), out.state, retain) != nil {
		out.code = "CACHE_UNAVAILABLE"
	} else {
		out.code = code
	}
	return
}
func (s *Service) disclosureResult(input disclosureInput, load disclosureLoad, extra M) M {
	matched := []any{}
	for _, row := range arr(load.saved["rows"]) {
		if input.symbol == "" || obj(row)["ticker"] == input.symbol {
			localized := maps.Clone(obj(row))
			delete(localized, "sourceUrl")
			for _, key := range []string{"sourcePeriod", "disclosureTimeLabel"} {
				if period := str(localized[key]); period != "" {
					localized[key] = disclosurePeriod(period, core.Language(input.lang))
				}
			}
			matched = append(matched, localized)
		}
	}
	rows := matched[:min(500, len(matched))]
	retry := int64(n(load.state["nextAttemptAt"]))
	if load.next > retry {
		retry = load.next
	}
	var next any
	if retry > s.now().UnixMilli() {
		next = iso(time.UnixMilli(retry))
	}
	source := M{}
	if p := str(load.saved["periodLabel"]); p != "" {
		source["periodLabel"] = disclosurePeriod(p, core.Language(input.lang))
	}
	validated := load.saved["validatedAt"]
	if validated == nil {
		validated = load.saved["fetchedAt"]
	}
	out := M{"dataset": input.dataset, "symbol": input.symbol, "configured": true, "source": source, "coverage": M{"sourceRows": n(load.saved["sourceRows"]), "matchedRows": len(matched), "displayedRows": len(rows), "pageOnly": true}, "checkedAt": iso(s.now()), "fetchedAt": load.saved["fetchedAt"], "validatedAt": validated, "nextRefreshAt": next, "retryAfterSeconds": math.Max(0, math.Ceil(float64(retry-s.now().UnixMilli())/1000)), "cacheMinutes": disclosureTTL(input.dataset).Minutes(), "rows": rows}
	if load.saved != nil {
		out["insights"] = buildDisclosureInsights(input.dataset, arr(load.saved["rows"]), input.symbol, s.now(), input.lang)
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}
func (s *Service) getDisclosure(ctx context.Context, input disclosureInput) M {
	lang := core.Language(input.lang)
	saved, state, host := s.cachedMap(ctx, dataKey(input.dataset)), s.cachedMap(ctx, stateKey(input.dataset)), s.cachedMap(ctx, hostKey)
	if n(host["nextAttemptAt"]) > n(state["nextAttemptAt"]) {
		state = host
	}
	load := disclosureLoad{saved: saved, state: state}
	if !input.refresh {
		status, message := "idle", lang.Text("暂无数据。", "No data available.")
		if saved != nil {
			status, message = "ready", ""
			if s.now().UnixMilli()-int64(n(saved["at"])) >= disclosureTTL(input.dataset).Milliseconds() {
				status, message = "stale", lang.Text("显示的是上次更新的数据。", "Showing data from the last update.")
			}
		}
		return s.disclosureResult(input, load, M{"status": status, "cached": saved != nil, "message": message})
	}
	// A cold reader must join the dataset flight before treating its reservation as cooldown.
	if saved != nil && n(state["nextAttemptAt"]) > float64(s.now().UnixMilli()) {
		status := "unavailable"
		if saved != nil {
			status = "stale"
			if str(state["code"]) == "" && s.now().UnixMilli()-int64(n(saved["at"])) < disclosureTTL(input.dataset).Milliseconds() {
				return s.disclosureResult(input, load, M{"status": "ready", "cached": true, "message": ""})
			}
		}
		code := str(state["code"])
		if code == "" {
			code = "SOURCE_COOLDOWN"
		}
		return s.disclosureResult(input, load, M{"status": status, "cached": saved != nil, "code": code, "message": disclosureMessages[code].Text(lang)})
	}
	load = s.loadDisclosure(ctx, input.dataset)
	status := "ready"
	extra := M{"cached": load.cached, "message": ""}
	if load.code != "" {
		status = "unavailable"
		if load.saved != nil {
			status = "stale"
		}
		extra["code"], extra["message"], extra["cached"] = load.code, disclosureMessages[load.code].Text(lang), load.saved != nil
	}
	if load.next > 0 {
		extra["nextAttemptAt"] = load.next
	}
	extra["status"] = status
	return s.disclosureResult(input, load, extra)
}

func (s *Service) disclosures(w http.ResponseWriter, r *http.Request) {
	lang, validLang := query(r, "lang", "")
	if !validLang || !core.ValidLanguage(lang) {
		errJSON(w, 400, core.RequestLanguage(r).Text("请选择有效的回答语言。", "Choose a supported language."))
		return
	}
	lang = string(core.RequestLanguage(r))
	dataset, a := query(r, "dataset", "congress")
	symbol, b := query(r, "symbol", "")
	refresh, c := query(r, "refresh", "0")
	if _, ok := datasets[dataset]; !a || !ok {
		errJSON(w, 400, core.RequestLanguage(r).Text("请选择国会交易、内部人交易或场外成交。", "Choose congressional trades, insider trades, or off-exchange volume."))
		return
	}
	if !b {
		errJSON(w, 400, core.RequestLanguage(r).Text("请输入美股代码，例如 NVDA。", "Enter a U.S. ticker such as NVDA."))
		return
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol != "" && !tickerRE.MatchString(symbol) {
		errJSON(w, 400, core.RequestLanguage(r).Text("请输入有效美股代码，例如 NVDA 或 BRK.B。", "Enter a valid U.S. ticker such as NVDA or BRK.B."))
		return
	}
	if !c || (refresh != "0" && refresh != "1") {
		errJSON(w, 400, core.RequestLanguage(r).Text("刷新参数不正确。", "Invalid refresh request."))
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if refresh == "1" && r.Method != http.MethodPost {
		core.JSON(w, 403, M{"code": "DISCLOSURES_OWNER_ONLY", "error": core.RequestLanguage(r).Text("请使用管理员刷新入口。", "Use the administrator refresh action.")})
		return
	}
	core.JSON(w, 200, s.getDisclosure(r.Context(), disclosureInput{dataset, symbol, r.Method == http.MethodPost, lang}))
}
