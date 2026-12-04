package market

import (
	"context"
	"encoding/json"
	"github.com/alicebob/miniredis/v2"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var marketProviderName = regexp.MustCompile(`(?i)Yahoo|雅虎|Finnhub|Quiver|Kalshi|Polymarket|StockTwits|AI-Trader|TradingView|Forex\s*Factory|外汇工厂|EDGAR|\b(SEC|BLS|BEA|CFTC|FRED)\b`)

func TestDataSourcesCoverEveryScheduledSourceWithoutSecrets(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("data sources contacted an upstream")
		return nil, nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "unit-news-key"
	ctx := context.Background()
	now := s.now()
	quote := providerFor(t, s, kindQuote)
	s.savePublicItem(ctx, publicSlot(now), quote, "NVDA", M{"price": 1}, nil)
	news := providerFor(t, s, kindNews)
	s.savePublicItem(ctx, publicSlot(now), news, "general", M{"articles": []any{}, "fetchedAt": now.UnixMilli()}, nil)

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/data-sources", nil))
	var body M
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || w.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Fatal(w.Code, w.Header(), err)
	}
	rows := map[string]M{}
	for _, item := range arr(body["sources"]) {
		row := obj(item)
		if n(row["cadenceSeconds"]) <= 0 || row["sourceUrl"] != nil || str(row["labelEn"]) == "" {
			t.Fatal("incomplete row", row)
		}
		rows[str(row["id"])] = row
	}
	want := []string{"ohlcv-series"}
	for _, p := range s.publicProviders() {
		if _, ok := p.(batchProvider); ok {
			want = append(want, "spark-intraday")
		} else {
			want = append(want, p.Kind())
		}
	}
	for dataset := range datasets {
		want = append(want, dataset)
	}
	for _, src := range agentSources {
		want = append(want, src.ID)
	}
	for _, id := range want {
		if rows[id] == nil {
			t.Fatal("missing row", id, body)
		}
	}
	if len(rows) != len(want) {
		t.Fatal("unexpected rows", len(rows), len(want))
	}
	for _, id := range []string{kindQuote, kindNews} {
		if row := rows[id]; row["updatedAt"] == nil || row["stale"] != false || row["enabled"] != true {
			t.Fatal("seeded snapshot", row)
		}
	}
	if row := rows[kindCOT]; row["updatedAt"] != nil || row["stale"] != true || row["group"] != "official" {
		t.Fatal("missing snapshot", row)
	}
	if row := rows["spark-intraday"]; n(row["cadenceSeconds"]) != intradaySparkCadence(now).Seconds() {
		t.Fatal("intraday cadence", row)
	}
	if row := rows["kalshi-fed"]; row["enabled"] != true || row["stale"] != true {
		t.Fatal("agent without a snapshot", row)
	}
	for _, secret := range []string{"Claude", "ChatGPT", "OpenAI", "DeepSeek", "api.elections.kalshi.com", "gamma-api.polymarket.com", "unit-news-key"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("leaked", secret)
		}
	}

	// Visible strings are vendor-neutral; only the internal id may name a vendor.
	for _, lang := range []string{"en", "zh"} {
		status, localized := request(t, mux, "/api/data-sources?lang="+lang)
		if status != 200 || len(arr(localized["sources"])) != len(rows) {
			t.Fatal(lang, status, localized)
		}
		for _, item := range arr(localized["sources"]) {
			for k, v := range obj(item) {
				if text, ok := v.(string); ok && k != "id" && marketProviderName.MatchString(text) {
					t.Fatal(lang, "provider name in", k, item)
				}
			}
		}
	}
	for _, src := range agentSources {
		if _, ok := agentSourceLabels[src.ID]; !ok {
			t.Fatal("agent source without a neutral label", src.ID)
		}
	}

	delete(s.app.Env, "FINNHUB_API_KEY")
	_ = s.app.Cache.Delete(ctx, "data:public:data-sources:v2") // the first response is cached for a minute
	if _, body := request(t, mux, "/api/data-sources"); func() bool {
		for _, item := range arr(body["sources"]) {
			if row := obj(item); row["id"] == kindNews {
				return row["enabled"] != false || row["stale"] != false
			}
		}
		return true
	}() {
		t.Fatal("news without a key must be disabled", body)
	}
}

func TestDataSourcesReadsCompleteFilingUniverseWithoutMovingCursors(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Fatal("status fetched upstream"); return nil, nil })
	s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	ctx := context.Background()
	_ = s.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}}}, officialStale)
	for _, entry := range []struct{ kind, id string }{{kindSECForm4, "0001045810"}, {kindAnalyst, "NVDA"}} {
		_ = s.store().SetShared(ctx, publicKey(entry.kind, entry.id), M{"slot": publicSlot(s.now()), "fetchedAt": iso(s.now()), "items": []any{}}, officialStale)
		_ = s.store().SetShared(ctx, publicKey(entry.kind, entry.id)+":attempt", M{"slot": publicSlot(s.now())}, officialStale)
	}
	before := len(redis.Keys())
	for i := 0; i < 2; i++ {
		code, body := callOfficial(t, s.dataSources, "/api/data-sources")
		if code != 200 {
			t.Fatal(code, body)
		}
		for _, item := range arr(body["sources"]) {
			row := obj(item)
			if row["id"] == kindSECForm4 || row["id"] == kindAnalyst {
				if row["enabled"] != true || row["stale"] != false || row["updatedAt"] != iso(s.now()) || row["sourceUrl"] != nil {
					t.Fatal(row)
				}
			}
		}
	}
	// The only write is the one-minute response cache.
	if len(redis.Keys()) != before+1 {
		t.Fatal("status wrote scheduler state", before, len(redis.Keys()))
	}
	for _, kind := range []string{kindSECForm4, kindAnalyst} {
		var cursor string
		if hit, _ := s.store().Get(ctx, publicKey("cursor", kind), &cursor); hit {
			t.Fatal("status moved cursor", kind, cursor)
		}
	}
}
