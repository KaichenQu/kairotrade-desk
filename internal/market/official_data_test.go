package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func officialFixture(t *testing.T, redis *miniredis.Miniredis, transport roundTripper) *Service {
	t.Helper()
	cache := core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { cache.Close() })
	s := New(&core.App{Env: map[string]string{"SEC_USER_AGENT": "KairoTrade/1.0 (+https://app.example.com)"}, Cache: cache, Client: &http.Client{Transport: transport}})
	s.now = func() time.Time { return time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC) }
	return s
}

func callOfficial(t *testing.T, handler http.HandlerFunc, target string) (int, M) {
	t.Helper()
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequest(http.MethodGet, target, nil))
	var body M
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return w.Code, body
}

func macroFixture() M {
	return M{"status": "REQUEST_SUCCEEDED", "Results": M{"series": []any{
		M{"seriesID": "CUUR0000SA0", "data": []any{M{"year": "2026", "period": "M09", "value": "330"}, M{"year": "2025", "period": "M09", "value": "300"}, M{"year": "2026", "period": "M13", "value": "999"}, M{"year": "2027", "period": "M01", "value": "999"}}},
		M{"seriesID": "LNS14000000", "data": []any{M{"year": "2026", "period": "M09", "value": "4.1"}}},
		M{"seriesID": "CUUR0000SA0L1E", "data": []any{M{"year": "2026", "period": "M09", "value": "260"}, M{"year": "2025", "period": "M09", "value": "250"}}},
		M{"seriesID": "CES0000000001", "data": []any{M{"year": "2026", "period": "M09", "value": "159350"}, M{"year": "2026", "period": "M08", "value": "159200"}, M{"year": "2026", "period": "M07", "value": "159300"}}},
		M{"seriesID": "CES0500000003", "data": []any{M{"year": "2026", "period": "M09", "value": "37.8"}, M{"year": "2025", "period": "M09", "value": "36"}}},
		M{"seriesID": "WPUFD4", "data": []any{M{"year": "2026", "period": "M09", "value": "150"}, M{"year": "2025", "period": "M09", "value": "125"}}},
	}}}
}

func decodeMacro(t *testing.T, value M) blsResponse {
	t.Helper()
	b, _ := json.Marshal(value)
	var raw blsResponse
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestOfficialMacroComputesMatchingYearAndNeverInventsMissingValue(t *testing.T) {
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	raw := decodeMacro(t, macroFixture())
	v, err := normalizeMacro(raw, now)
	if err != nil || v["status"] != "ready" || v["asOf"] != "2026-09" {
		t.Fatal(v, err)
	}
	rows := arr(v["items"])
	if math.Abs(n(obj(rows[0])["value"])-10) > 1e-10 || obj(rows[0])["comparisonPeriod"] != "2025-09" || obj(rows[2])["value"] != 4.1 {
		t.Fatal(rows)
	}
	for i, want := range map[int]float64{1: 4, 3: 15, 4: 5, 5: 20} {
		if got := n(obj(rows[i])["value"]); math.Abs(got-want) > 1e-9 || obj(rows[i])["status"] != "ready" {
			t.Fatal(i, rows[i])
		}
	}
	if obj(rows[3])["unit"] != "万人" || obj(rows[3])["comparisonPeriod"] != "2026-08" || obj(rows[1])["comparisonPeriod"] != "2025-09" {
		t.Fatal(rows)
	}
	// The previous release is the same figure one month earlier, taken from BLS's earlier observations.
	if math.Abs(n(obj(rows[3])["previousValue"])+10) > 1e-9 || obj(rows[3])["previousPeriod"] != "2026-08" {
		t.Fatal(rows[3])
	}
	if _, ok := obj(rows[0])["previousValue"]; ok {
		t.Fatal("previous CPI release lacks its year-earlier base and must stay missing", rows[0])
	}
	raw.Results.Series[0].Data = raw.Results.Series[0].Data[:1]
	raw.Results.Series[3].Data = raw.Results.Series[3].Data[:1]
	v, err = normalizeMacro(raw, now)
	if err != nil || v["status"] != "partial" || obj(arr(v["items"])[0])["value"] != nil || obj(arr(v["items"])[0])["period"] != "2026-09" {
		t.Fatal("missing denominator was fabricated", v, err)
	}
	if p := obj(arr(v["items"])[3]); p["value"] != nil || p["status"] != "unavailable" || p["id"] != "payrolls" {
		t.Fatal("missing payroll comparison month was fabricated", p)
	}
	raw.Status = "REQUEST_NOT_PROCESSED"
	if _, err := normalizeMacro(raw, now); err == nil {
		t.Fatal("source failure accepted")
	}
}

func TestOfficialMacroNonfiniteDerivedValuesStayUnavailable(t *testing.T) {
	raw := decodeMacro(t, macroFixture())
	raw.Results.Series[0].Data[0].Value = "1e308"
	raw.Results.Series[0].Data[1].Value = "1e-308"
	v, err := normalizeMacro(raw, time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC))
	if err != nil || v["status"] != "partial" || obj(arr(v["items"])[0])["value"] != nil {
		t.Fatal(v, err)
	}
}

func TestOfficialSECContactURLIsAcceptedWithoutRequiringUserEmail(t *testing.T) {
	s := &Service{app: &core.App{Env: map[string]string{}}}
	for _, test := range []struct {
		agent string
		valid bool
	}{
		{"KairoTrade/1.0 (+https://app.example.com)", true},
		{"KairoTrade ops@example.invalid", true},
		{"KairoTrade", false},
		{"KairoTrade (+https://user:password@example.invalid)", false},
		{"KairoTrade (+http://example.invalid)", false},
		{"KairoTrade (+https://example.invalid)\r\nAuthorization: secret", false},
	} {
		s.app.Env["SEC_USER_AGENT"] = test.agent
		if (s.secAgent() != "") != test.valid {
			t.Errorf("contact validation mismatch: %q", test.agent)
		}
	}
}

func TestOfficialMacroSharedAcrossInstancesAndOneBatchPerDay(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != "https://api.bls.gov/publicAPI/v1/timeseries/data/" || r.Method != "POST" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected official request", r.URL, r.Method)
		}
		var payload M
		if json.NewDecoder(r.Body).Decode(&payload) != nil || fmt.Sprint(payload["seriesid"]) != "[CUUR0000SA0 CUUR0000SA0L1E LNS14000000 CES0000000001 CES0500000003 WPUFD4]" || payload["startyear"] != "2024" || payload["endyear"] != "2026" {
			t.Error(payload)
		}
		return jsonResponse(macroFixture()), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	status, pending := callOfficial(t, a.Macro, "/api/macro?lang=zh")
	if status != 503 || pending["code"] != "SNAPSHOT_PENDING" || calls.Load() != 0 {
		t.Fatal(status, pending, calls.Load())
	}
	slot := publicSlot(a.now())
	a.syncPublicItem(context.Background(), slot, providerFor(t, a, kindMacro), "us")
	b.syncPublicItem(context.Background(), slot, providerFor(t, b, kindMacro), "us")
	status, v := callOfficial(t, b.Macro, "/api/macro?lang=zh")
	if status != 200 || calls.Load() != 1 || v["cached"] != true || v["asOf"] != "2026-09" {
		t.Fatal(status, v, calls.Load())
	}
	b.now = func() time.Time { return a.now().Add(12 * time.Hour) }
	b.syncPublicItem(context.Background(), publicSlot(b.now()), providerFor(t, b, kindMacro), "us")
	b.syncPublicItem(context.Background(), publicSlot(b.now()), providerFor(t, b, kindMacro), "us")
	if calls.Load() != 2 {
		t.Fatal("each UTC window should collect once", calls.Load())
	}
}

func TestOfficialMacroFailureRetainsDailyBudgetEvenAfterErrorCacheCleared(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	transport := roundTripper(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return htmlResponse("do not expose upstream content", 503), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	slot := publicSlot(a.now())
	a.syncPublicItem(context.Background(), slot, providerFor(t, a, kindMacro), "us")
	b.syncPublicItem(context.Background(), slot, providerFor(t, b, kindMacro), "us")
	status, pending := callOfficial(t, b.Macro, "/api/macro?lang=zh")
	if status != 503 || pending["code"] != "SNAPSHOT_PENDING" || calls.Load() != 1 {
		t.Fatal(status, pending, calls.Load())
	}
	redis.FastForward(25 * time.Hour)
	c := officialFixture(t, redis, transport)
	c.now = func() time.Time { return a.now().Add(25 * time.Hour) }
	c.syncPublicItem(context.Background(), publicSlot(c.now()), providerFor(t, c, kindMacro), "us")
	if calls.Load() != 2 {
		t.Fatal("next daily budget was never renewed", calls.Load())
	}
}

func TestOfficialSourcesFailClosedWithoutHealthySharedCache(t *testing.T) {
	for _, address := range []string{"", "invalid configured redis URL"} {
		t.Run(address, func(t *testing.T) {
			cache := core.NewCache(address)
			defer cache.Close()
			s := New(&core.App{Env: map[string]string{"SEC_USER_AGENT": "KairoTrade ops@example.invalid"}, Cache: cache, Client: &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) {
				t.Error("upstream requested without shared coordination")
				return nil, errors.New("forbidden")
			})}})
			for _, test := range []struct {
				path    string
				handler http.HandlerFunc
			}{{"/api/macro?lang=zh", s.Macro}, {"/api/filings?symbol=NVDA", s.Filings}} {
				status, v := callOfficial(t, test.handler, test.path)
				if status != 503 || v["code"] != "SHARED_CACHE_REQUIRED" {
					t.Fatal(status, v)
				}
			}
		})
	}
}

func TestOfficialMacroStaleDataRemainsBoundedDuringRedisOutage(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) {
		t.Error("public GET called source")
		return nil, errors.New("offline")
	})
	value, _ := normalizeMacro(decodeMacro(t, macroFixture()), s.now())
	value["fetchedAt"] = iso(s.now().Add(-25 * time.Hour))
	value["slot"] = publicSlot(s.now().Add(-25 * time.Hour))
	if err := s.app.Cache.SetShared(context.Background(), publicKey("official-macro", "us"), value, officialStale); err != nil {
		t.Fatal(err)
	}
	status, v := callOfficial(t, s.Macro, "/api/macro?lang=zh")
	if status != 200 || v["stale"] != true || v["status"] != "stale" || obj(arr(v["items"])[0])["value"] == nil {
		t.Fatal(status, v)
	}
	if err := s.app.Cache.Delete(context.Background(), publicKey("official-macro", "us")); err != nil {
		t.Fatal(err)
	}
	status, v = callOfficial(t, s.Macro, "/api/macro?lang=zh")
	if status != 503 || v["code"] != "SNAPSHOT_PENDING" || len(arr(v["items"])) != 0 {
		t.Fatal("expired observations leaked", status, v)
	}
}

func TestOfficialSECRequiresExplicitContactAndValidSingleSymbol(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) {
		t.Error("unconfigured SEC requested")
		return nil, errors.New("forbidden")
	})
	delete(s.app.Env, "SEC_USER_AGENT")
	status, v := callOfficial(t, s.Filings, "/api/filings?symbol=NVDA")
	if status != 503 || v["code"] != "SEC_USER_AGENT_REQUIRED" {
		t.Fatal(status, v)
	}
	for _, path := range []string{"/api/filings", "/api/filings?symbol=NVDA&symbol=AAPL", "/api/filings?symbol=https%3A%2F%2Fexample.com", "/api/filings?symbol=..%2FNVDA"} {
		status, _ := callOfficial(t, s.Filings, path)
		if status != 400 {
			t.Fatal(path, status)
		}
	}
}

func secFixture() secSubmissions {
	var raw secSubmissions
	r := &raw.Filings.Recent
	r.Form = []string{"10-Q", "8-K", "4", "10-K", "8-K", "4", "S-1", "8-K", "8-K"}
	r.Date = []string{"2026-10-01", "2026-10-02", "2026-10-03", "2026-10-04", "2026-10-05", "2026-10-06", "2026-10-07", "2026-10-08", "bad-date"}
	for i := range r.Form {
		r.Accession = append(r.Accession, fmt.Sprintf("0001045810-26-%06d", i+1))
		r.Document = append(r.Document, "report.htm")
	}
	r.Document[7] = "../secret.htm"
	return raw
}

func TestOfficialSECLinksAreBoundedOrderedAndValidated(t *testing.T) {
	v := normalizeFilings(secFixture(), 1045810, time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC))
	items := arr(v["items"])
	if len(items) != 5 || v["asOf"] != "2026-10-06" || obj(items[4])["date"] != "2026-10-02" {
		t.Fatal(v)
	}
	for _, raw := range items {
		row := obj(raw)
		if !strings.HasPrefix(str(row["url"]), "https://www.sec.gov/Archives/edgar/data/1045810/000104581026") || strings.Contains(str(row["url"]), "..") || row["form"] == "S-1" {
			t.Fatal(row)
		}
	}
}

func TestOfficialSECCachesTickerMapAndFilingsAcrossInstances(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("User-Agent") != "KairoTrade/1.0 (+https://app.example.com)" || r.Header.Get("Authorization") != "" {
			t.Error("missing explicit contact or credentials leaked", r.Header)
		}
		redis.FastForward(300 * time.Millisecond)
		switch r.URL.String() {
		case "https://www.sec.gov/files/company_tickers.json":
			return jsonResponse(M{"0": secTicker{CIK: 1045810, Ticker: "NVDA", Title: "NVIDIA CORP"}}), nil
		case "https://data.sec.gov/submissions/CIK0001045810.json":
			return jsonResponse(secFixture()), nil
		default:
			t.Error("unexpected source", r.URL)
			return nil, errors.New("forbidden")
		}
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	status, pending := callOfficial(t, a.Filings, "/api/filings?symbol=nvda")
	if status != 503 || pending["code"] != "SNAPSHOT_PENDING" || calls.Load() != 0 {
		t.Fatal(status, pending, calls.Load())
	}
	slot := publicSlot(a.now())
	a.syncPublicItem(context.Background(), slot, providerFor(t, a, kindSECTickers), "us")
	status, pending = callOfficial(t, b.Filings, "/api/filings?symbol=nvda")
	if status != 503 || pending["code"] != "SNAPSHOT_PENDING" || calls.Load() != 1 {
		t.Fatal(status, pending, calls.Load())
	}
	a.syncPublicItem(context.Background(), slot, providerFor(t, a, kindSECFilings), "0001045810")
	status, v := callOfficial(t, b.Filings, "/api/filings?symbol=nvda")
	if status != 200 || v["cik"] != "0001045810" || len(arr(v["items"])) != 5 || v["cached"] != true {
		t.Fatal(status, v)
	}
	status, v = callOfficial(t, b.Filings, "/api/filings?symbol=UNKNOWN")
	if status != 404 || v["code"] != "SYMBOL_NOT_FOUND" || calls.Load() != 2 {
		t.Fatal(status, v, calls.Load())
	}
}

func TestOfficialSECSharedRateSlotCannotBeBypassed(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) {
		t.Error("shared SEC slot bypassed")
		return nil, errors.New("forbidden")
	})
	if err := s.officialLease(context.Background(), "official:sec:request-slot:v1", time.Second); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := s.secJSON(ctx, "https://www.sec.gov/files/company_tickers.json", &M{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestOfficialSourceBoundsAndRedirects(t *testing.T) {
	for _, mode := range []string{"oversized", "redirect", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			redis := miniredis.RunT(t)
			var calls int
			s := officialFixture(t, redis, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "api.bls.gov" {
					t.Error("redirect followed", r.URL)
				}
				if mode == "redirect" {
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://untrusted.invalid/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				if mode == "oversized" {
					return htmlResponse(strings.Repeat("x", (1<<20)+1), 200), nil
				}
				return htmlResponse("not JSON; private upstream text", 200), nil
			})
			_, err := s.fetchMacro(context.Background())
			if err == nil || calls != 1 || strings.Contains(err.Error(), "private upstream") {
				t.Fatal(err, calls)
			}
		})
	}
}
