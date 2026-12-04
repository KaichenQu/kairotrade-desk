package market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const officialTTL = 24 * time.Hour
const officialStale = 7 * 24 * time.Hour

var officialBusy = errors.New("OFFICIAL_REQUEST_LIMIT")
var secSymbol = regexp.MustCompile(`^[A-Z][A-Z0-9.-]{0,14}$`)
var secAccession = regexp.MustCompile(`^[0-9]{10}-[0-9]{2}-[0-9]{6}$`)
var secDocument = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
var secContact = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)

// Official sources use strict shared leases even when Remember can serve local data.
func (s *Service) officialLease(ctx context.Context, key string, ttl time.Duration) error {
	if s.app.Cache == nil || s.app.Cache.Status()["configured"] != true {
		return core.ErrCacheUnavailable
	}
	_, acquired, err := s.store().Acquire(ctx, key, ttl)
	if err != nil {
		return core.ErrCacheUnavailable
	}
	if !acquired {
		return officialBusy
	}
	// Retain this lease until expiry, including after upstream errors.
	return nil
}

func (s *Service) officialJSON(ctx context.Context, method, target, agent string, payload any, limit int64, out any) error {
	b, err := s.officialBytes(ctx, method, target, agent, payload, limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (s *Service) officialBytes(ctx context.Context, method, target, agent string, payload any, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var body *bytes.Reader
	if payload == nil {
		body = bytes.NewReader(nil)
	} else {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, application/xml, text/xml")
	req.Header.Set("User-Agent", agent)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("official source unavailable")
	}
	b, err := readLimited(res.Body, limit)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func officialSource(id string, lang core.Language) M {
	if id == "calendar" {
		return M{"id": id, "unofficial": true, "keyless": true}
	}
	return M{"id": id}
}

func withoutRecordURLs(items []any) []any {
	if items == nil {
		return nil
	}
	out := make([]any, len(items))
	for i, raw := range items {
		item := maps.Clone(obj(raw))
		delete(item, "url")
		out[i] = item
	}
	return out
}

func (s *Service) officialBody(ctx context.Context, id string, result core.CacheResult[M], err error, extra M) (M, int) {
	lang := core.ContextLanguage(ctx)
	body := M{"status": "unavailable", "source": officialSource(id, lang), "items": []any{}, "asOf": nil,
		"fetchedAt": nil, "checkedAt": iso(s.now()), "cached": result.Cached, "stale": result.Stale, "cacheSeconds": 43200}
	for k, v := range result.Value {
		if k != "form4Filings" {
			body[k] = v
		}
	}
	for k, v := range extra {
		body[k] = v
	}
	if err != nil {
		if body["code"] == nil {
			body["code"], body["error"] = "SOURCE_UNAVAILABLE", lang.Text("官方数据暂时不可用。", "Official data is temporarily unavailable.")
		}
		if errors.Is(err, core.ErrCacheUnavailable) {
			body["code"], body["error"] = "SHARED_CACHE_REQUIRED", lang.Text("官方数据暂时不可用，请稍后重试。", "Official data is temporarily unavailable. Please try again later.")
		} else if errors.Is(err, officialBusy) || errors.Is(err, core.ErrSourceCooldown) || errors.Is(err, core.ErrCacheBusy) {
			body["code"], body["error"] = "SOURCE_COOLDOWN", lang.Text("官方数据正在更新，请稍后再试。", "Official data is being updated. Check back shortly.")
		}
		return body, 503
	}
	body["partial"] = body["status"] == "partial" || body["partial"] == true
	if result.Stale {
		body["status"] = "stale"
	}
	body["stale"] = result.Stale
	return body, 200
}

type blsResponse struct {
	Status  string `json:"status"`
	Results struct {
		Series []struct {
			ID   string `json:"seriesID"`
			Data []struct {
				Year   string `json:"year"`
				Period string `json:"period"`
				Value  string `json:"value"`
			} `json:"data"`
		} `json:"series"`
	} `json:"Results"`
}

// macroDefs lists every BLS series in one request. kind: "yoy" is the percent change against the same
// month a year earlier, "mom" the month-over-month level change scaled by div (payrolls: thousands to 万人),
// "level" the published value. maxV bounds a valid raw observation.
var macroDefs = []struct {
	id, series, kind string
	label, unit      core.Bilingual
	div, maxV        float64
}{
	{"cpi-yoy", "CUUR0000SA0", "yoy", core.Copy("CPI 同比", "CPI YoY"), core.Copy("%", "%"), 1, math.MaxFloat64},
	{"core-cpi-yoy", "CUUR0000SA0L1E", "yoy", core.Copy("核心 CPI 同比", "Core CPI YoY"), core.Copy("%", "%"), 1, math.MaxFloat64},
	{"unemployment", "LNS14000000", "level", core.Copy("失业率", "Unemployment rate"), core.Copy("%", "%"), 1, 100},
	{"payrolls", "CES0000000001", "mom", core.Copy("非农新增", "Nonfarm payrolls change"), core.Copy("万人", "10,000 jobs"), 10, math.MaxFloat64},
	{"wages-yoy", "CES0500000003", "yoy", core.Copy("时薪同比", "Hourly earnings YoY"), core.Copy("%", "%"), 1, math.MaxFloat64},
	{"ppi-yoy", "WPUFD4", "yoy", core.Copy("PPI 同比", "PPI YoY"), core.Copy("%", "%"), 1, math.MaxFloat64},
}

func macroSeriesIDs() []string {
	ids := make([]string, len(macroDefs))
	for i, def := range macroDefs {
		ids[i] = def.series
	}
	return ids
}

func normalizeMacro(raw blsResponse, now time.Time) (M, error) {
	if raw.Status != "REQUEST_SUCCEEDED" {
		return nil, errors.New("BLS response did not succeed")
	}
	wanted := map[string]bool{}
	for _, id := range macroSeriesIDs() {
		wanted[id] = true
	}
	series := map[string]map[string]float64{}
	for _, source := range raw.Results.Series {
		if !wanted[source.ID] {
			continue
		}
		if series[source.ID] != nil {
			return nil, errors.New("duplicate BLS series")
		}
		maxV := 0.0
		for _, def := range macroDefs {
			if def.series == source.ID {
				maxV = def.maxV
			}
		}
		values := map[string]float64{}
		for _, row := range source.Data {
			year, e1 := strconv.Atoi(row.Year)
			month, e2 := strconv.Atoi(strings.TrimPrefix(row.Period, "M"))
			v, e3 := strconv.ParseFloat(row.Value, 64)
			_, finite := number(v)
			if e1 != nil || e2 != nil || e3 != nil || !finite || year < 1900 || row.Period != fmt.Sprintf("M%02d", month) || month < 1 || month > 12 || time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).After(now) {
				continue
			}
			if v < 0 || v > maxV || (v == 0 && source.ID != "LNS14000000") {
				continue
			}
			period := fmt.Sprintf("%04d-%02d", year, month)
			if _, duplicate := values[period]; duplicate {
				return nil, errors.New("duplicate BLS observation")
			}
			values[period] = v
		}
		series[source.ID] = values
	}
	items := []any{}
	available, asOf := 0, ""
	for _, def := range macroDefs {
		values := series[def.series]
		latest := ""
		for period := range values {
			if period > latest {
				latest = period
			}
		}
		// derive returns the published figure for period and the period it was compared against, if any.
		derive := func(period string) (float64, string, bool) {
			v, ok := values[period]
			if !ok {
				return 0, "", false
			}
			if def.kind != "yoy" && def.kind != "mom" {
				return v, "", true
			}
			d, _ := time.Parse("2006-01", period)
			previous := d.AddDate(-1, 0, 0).Format("2006-01")
			if def.kind == "mom" {
				previous = d.AddDate(0, -1, 0).Format("2006-01")
			}
			base, ok := values[previous]
			if !ok || base <= 0 {
				return 0, "", false
			}
			out := (v/base - 1) * 100
			if def.kind == "mom" {
				out = (v - base) / def.div
			}
			_, finite := number(out)
			return out, previous, finite
		}
		item := M{"id": def.id, "label": def.label.Text(core.Chinese), "sourceSeries": def.series, "unit": def.unit.Text(core.Chinese), "value": nil, "period": nil, "status": "unavailable"}
		if latest != "" {
			item["period"] = latest
			if out, compared, ok := derive(latest); ok {
				item["value"] = out
				if compared != "" {
					item["comparisonPeriod"] = compared
				}
				d, _ := time.Parse("2006-01", latest)
				prior := d.AddDate(0, -1, 0).Format("2006-01")
				if before, _, ok := derive(prior); ok {
					item["previousValue"], item["previousPeriod"] = before, prior
				}
			}
		}
		if item["value"] != nil {
			item["status"] = "ready"
			available++
			if latest > asOf {
				asOf = latest
			}
		}
		items = append(items, item)
	}
	if available == 0 {
		return nil, errors.New("BLS observations unavailable")
	}
	status := "ready"
	if available < len(macroDefs) {
		status = "partial"
	}
	return M{"status": status, "items": items, "asOf": asOf, "fetchedAt": iso(now)}, nil
}

// Macro returns published monthly observations, never a realtime estimate.
func (s *Service) Macro(w http.ResponseWriter, r *http.Request) {
	ctx := core.WithRequestLanguage(r, "").Context()
	body, status := s.macroData(ctx)
	if status == 200 {
		// Only the strip gets tones; research evidence reads macroData and never carries a model tone.
		s.attachMacroTones(ctx, body)
		localizeMacroItems(body, core.ContextLanguage(ctx))
	}
	w.Header().Set("Cache-Control", "no-store")
	core.JSON(w, status, body)
}
func (s *Service) macroData(ctx context.Context) (M, int) {
	if s.app.Cache == nil {
		return s.officialBody(ctx, "bls", core.CacheResult[M]{}, core.ErrCacheUnavailable, nil)
	}
	value := s.publicSnapshot(ctx, kindMacro, "us")
	if value == nil {
		return s.officialPending(ctx, "bls", nil)
	}
	return s.officialBody(ctx, "bls", s.officialResult(value), nil, nil)
}

func localizeMacroItems(body M, lang core.Language) {
	for _, raw := range arr(body["items"]) {
		item := obj(raw)
		for _, def := range macroDefs {
			if item["id"] == def.id {
				item["label"], item["unit"] = def.label.Text(lang), def.unit.Text(lang)
				break
			}
		}
	}
}

func (s *Service) fetchMacro(ctx context.Context) (M, error) {
	// syncPublicItem gates each slot; official sources still require the shared cache.
	if s.app.Cache.Status()["configured"] != true {
		return nil, core.ErrCacheUnavailable
	}
	now := s.now().UTC()
	var raw blsResponse
	payload := M{"seriesid": macroSeriesIDs(), "startyear": strconv.Itoa(now.Year() - 2), "endyear": strconv.Itoa(now.Year())}
	if err := s.officialJSON(ctx, http.MethodPost, "https://api.bls.gov/publicAPI/v1/timeseries/data/", "KairoTrade/1.0", payload, 1<<20, &raw); err != nil {
		return nil, err
	}
	return normalizeMacro(raw, now)
}

func (s *Service) officialResult(value M) core.CacheResult[M] {
	return core.CacheResult[M]{Value: value, Cached: true, Stale: int64(n(value["slot"])) < publicSlot(s.now()) || s.now().Sub(parseISO(value["fetchedAt"])) >= officialTTL}
}

func (s *Service) officialPending(ctx context.Context, id string, extra M) (M, int) {
	lang := core.ContextLanguage(ctx)
	if s.app.Cache.Status()["connected"] != true {
		return s.officialBody(ctx, id, core.CacheResult[M]{}, core.ErrCacheUnavailable, extra)
	}
	if extra == nil {
		extra = M{}
	}
	extra["code"], extra["error"], extra["retryAfterSeconds"] = "SNAPSHOT_PENDING", lang.Text("官方数据正在准备，请稍后再试。", "Official data is being prepared. Check back shortly."), 60
	return s.officialBody(ctx, id, core.CacheResult[M]{}, errors.New("snapshot pending"), extra)
}

func (s *Service) secAgent() string {
	agent := strings.TrimSpace(s.app.Get("SEC_USER_AGENT", ""))
	if len(agent) > 256 || strings.IndexFunc(agent, unicode.IsControl) >= 0 {
		return ""
	}
	contact := false
	for _, word := range strings.Fields(agent) {
		value := strings.TrimRight(strings.TrimLeft(word, "(+"), ")")
		u, err := url.Parse(value)
		if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.User != nil {
			return ""
		}
		contact = contact || secContact.MatchString(value)
		if err == nil && u.Scheme == "https" && strings.Contains(u.Hostname(), ".") && u.User == nil && u.RawQuery == "" && u.Fragment == "" {
			contact = true
		}
	}
	if !contact {
		return ""
	}
	return agent
}

func (s *Service) secJSON(ctx context.Context, target string, out any) error {
	b, err := s.secBytes(ctx, target)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (s *Service) secBytes(ctx context.Context, target string) ([]byte, error) {
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		err := s.officialLease(ctx, "official:sec:request-slot:v1", 250*time.Millisecond)
		if err == nil {
			return s.officialBytes(ctx, http.MethodGet, target, s.secAgent(), nil, 8<<20)
		}
		if !errors.Is(err, officialBusy) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, officialBusy
		case <-time.After(50 * time.Millisecond):
		}
	}
}

type secTicker struct {
	CIK    int64  `json:"cik_str"`
	Ticker string `json:"ticker"`
	Title  string `json:"title"`
}

type secSubmissions struct {
	Filings struct {
		Recent struct {
			Accession []string `json:"accessionNumber"`
			Date      []string `json:"filingDate"`
			Form      []string `json:"form"`
			Document  []string `json:"primaryDocument"`
		} `json:"recent"`
	} `json:"filings"`
}

func secFilingItems(raw secSubmissions, cik int64, now time.Time) []any {
	recent := raw.Filings.Recent
	items := []any{}
	seen := map[string]bool{}
	for i, form := range recent.Form {
		if i >= len(recent.Accession) || i >= len(recent.Date) || i >= len(recent.Document) || (form != "10-K" && form != "10-Q" && form != "8-K" && form != "4") {
			continue
		}
		accession, date, document := recent.Accession[i], recent.Date[i], recent.Document[i]
		d, err := time.Parse("2006-01-02", date)
		if err != nil || d.After(now) || !secAccession.MatchString(accession) || seen[accession] || len(document) > 512 || document == "" {
			continue
		}
		valid := true
		for _, part := range strings.Split(document, "/") {
			if part == "." || part == ".." || !secDocument.MatchString(part) {
				valid = false
			}
		}
		if !valid {
			continue
		}
		seen[accession] = true
		target := fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%d/%s/%s", cik, strings.ReplaceAll(accession, "-", ""), document)
		items = append(items, M{"id": accession, "form": form, "date": date, "title": "Form " + form, "url": target})
	}
	sort.SliceStable(items, func(i, j int) bool { return str(obj(items[i])["date"]) > str(obj(items[j])["date"]) })
	return items
}

func normalizeFilings(raw secSubmissions, cik int64, now time.Time) M {
	items := secFilingItems(raw, cik, now)
	if len(items) > 5 {
		items = items[:5]
	}
	var asOf any
	if len(items) > 0 {
		asOf = obj(items[0])["date"]
	}
	return M{"status": "ready", "items": items, "asOf": asOf, "fetchedAt": iso(now)}
}

func (s *Service) fetchSECTickers(ctx context.Context) (M, error) {
	if s.secAgent() == "" {
		return nil, errors.New("SEC contact missing")
	}
	var raw map[string]secTicker
	if err := s.secJSON(ctx, "https://www.sec.gov/files/company_tickers.json", &raw); err != nil {
		return nil, err
	}
	out := M{}
	for _, row := range raw {
		if row.CIK > 0 && row.CIK <= 9999999999 && secSymbol.MatchString(row.Ticker) {
			out[row.Ticker] = M{"cik": row.CIK, "title": row.Title}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("SEC ticker map unavailable")
	}
	return M{"tickers": out, "fetchedAt": iso(s.now())}, nil
}

func (s *Service) fetchSECSubmissions(ctx context.Context, cik int64) (M, error) {
	if s.secAgent() == "" {
		return nil, errors.New("SEC contact missing")
	}
	var raw secSubmissions
	if err := s.secJSON(ctx, fmt.Sprintf("https://data.sec.gov/submissions/CIK%010d.json", cik), &raw); err != nil {
		return nil, err
	}
	if raw.Filings.Recent.Form == nil {
		return nil, errors.New("SEC submission format unavailable")
	}
	value := normalizeFilings(raw, cik, s.now())
	value["form4Filings"] = form4Candidates(raw, cik, s.now())
	return value, nil
}

// Filings returns official submission links for one validated SEC ticker.
func (s *Service) Filings(w http.ResponseWriter, r *http.Request) {
	symbol, valid := query(r, "symbol", "")
	if !valid {
		core.JSON(w, 400, M{"code": "INVALID_SYMBOL", "error": core.RequestLanguage(r).Text("请提供有效的股票代码。", "Enter a valid stock ticker.")})
		return
	}
	body, status := s.filingsData(core.WithRequestLanguage(r, "").Context(), symbol)
	if status == 200 || status == 503 {
		w.Header().Set("Cache-Control", "no-store")
	}
	body["items"] = withoutRecordURLs(arr(body["items"]))
	core.JSON(w, status, body)
}
func (s *Service) filingsData(ctx context.Context, symbol string) (M, int) {
	return s.secSymbolData(ctx, symbol, false)
}

func (s *Service) secSymbolData(ctx context.Context, symbol string, transactions bool) (M, int) {
	lang := core.ContextLanguage(ctx)
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if !secSymbol.MatchString(symbol) {
		return M{"code": "INVALID_SYMBOL", "error": lang.Text("请提供有效的股票代码。", "Enter a valid stock ticker.")}, 400
	}
	if s.secAgent() == "" {
		return s.officialBody(ctx, "sec", core.CacheResult[M]{}, errors.New("SEC contact missing"), M{"symbol": symbol, "code": "SEC_USER_AGENT_REQUIRED", "error": lang.Text("申报数据尚未配置。", "Filings are not configured.")})
	}
	if s.app.Cache == nil {
		return s.officialBody(ctx, "sec", core.CacheResult[M]{}, core.ErrCacheUnavailable, M{"symbol": symbol})
	}
	s.registerPublic(ctx, registrySEC, []string{symbol}, 50)
	tickers := s.publicSnapshot(ctx, kindSECTickers, "us")
	if tickers == nil {
		return s.officialPending(ctx, "sec", M{"symbol": symbol})
	}
	company := obj(obj(tickers["tickers"])[strings.ReplaceAll(symbol, ".", "-")])
	cik := int64(n(company["cik"]))
	if cik <= 0 {
		return M{"code": "SYMBOL_NOT_FOUND", "error": lang.Text("股票代码目录中没有该标的。", "The ticker was not found in the listed company directory."), "symbol": symbol, "source": officialSource("sec", lang), "items": []any{}}, 404
	}
	id := fmt.Sprintf("%010d", cik)
	value := s.publicSnapshot(ctx, kindSECFilings, id)
	if transactions {
		value = s.publicSnapshot(ctx, kindSECForm4, id)
	}
	if value == nil {
		return s.officialPending(ctx, "sec", M{"symbol": symbol, "cik": fmt.Sprintf("%010d", cik)})
	}
	result := s.officialResult(value)
	result.Stale = result.Stale || s.officialResult(tickers).Stale
	return s.officialBody(ctx, "sec", result, nil, M{"symbol": symbol, "cik": fmt.Sprintf("%010d", cik)})
}
