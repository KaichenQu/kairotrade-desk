package market

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanHotSymbolsJoinGuestQuoteAndSparkCollection(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if strings.Contains(r.URL.Path, "/spark") {
			return jsonResponse(M{"ZZHOT": M{"timestamp": []any{1794491700, 1794492000}, "close": []any{104, 105}, "previousClose": 100}}), nil
		}
		return jsonResponse(quoteValue()), nil
	})
	now := time.Date(2026, 11, 12, 14, 6, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ctx := context.Background()
	if slices.Contains(s.quoteIDs(ctx), "ZZHOT") || slices.Contains(s.intradaySparkIDs(ctx), "ZZHOT:1d") {
		t.Fatal("fixture already scheduled")
	}
	list := M{"date": "2026-11-12", "generatedAt": iso(now), "symbols": []any{M{"symbol": "ZZHOT"}, M{"symbol": "BRK.B"}}}
	if err := s.store().SetShared(ctx, "public:scan:hot:v1:2026-11-12", list, publicSnapshotTTL); err != nil {
		t.Fatal(err)
	}
	for _, symbol := range []string{"ZZHOT", "BRK-B"} {
		if !slices.Contains(s.quoteIDs(ctx), symbol) || !slices.Contains(s.intradaySparkIDs(ctx), symbol+":1d") {
			t.Fatal("hot name missing from provider IDs", symbol)
		}
	}
	// Anonymous cache reads do not contact providers or grow the registries.
	request(t, mux, "/api/quotes?symbols=ZZHOT")
	request(t, mux, "/api/spark?symbols=ZZHOT&range=1d")
	if calls.Load() != 0 {
		t.Fatal("guest request fetched upstream")
	}
	s.syncPublicItem(ctx, publicSlot(now), providerFor(t, s, kindQuote), "ZZHOT")
	p := providerFor(t, s, kindSpark).(batchProvider)
	s.syncPublicBatches(ctx, publicSlot(now, p.Cadence(now)), p, []string{"ZZHOT:1d"})
	before := calls.Load()
	_, quotes := request(t, mux, "/api/quotes?symbols=ZZHOT")
	_, spark := request(t, mux, "/api/spark?symbols=ZZHOT&range=1d")
	if before != 2 || calls.Load() != before || n(obj(obj(quotes["quotes"])["ZZHOT"])["price"]) != 105 || len(arr(obj(spark["ZZHOT"])["close"])) != 2 {
		t.Fatal(calls.Load(), quotes, spark)
	}
	for _, kind := range []string{kindQuote, kindSpark} {
		if ids := s.publicEntries(ctx, kind, nil); len(ids) != 0 {
			t.Fatal("guest changed registry", kind, ids)
		}
	}
}

func TestScanHotSymbolsRetentionValidationAndReplacement(t *testing.T) {
	for _, mode := range []string{"fallback", "ny_date", "empty", "expired", "invalid", "bounded", "decode_failure"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testService(t, nil)
			now := time.Date(2026, 11, 12, 14, 6, 0, 0, time.UTC)
			if mode == "ny_date" {
				now = time.Date(2026, 11, 12, 1, 0, 0, 0, time.UTC)
			}
			s.now = func() time.Time { return now }
			ctx := context.Background()
			date := now.In(marketLocation).Format("2006-01-02")
			oldDate := now.In(marketLocation).AddDate(0, 0, -1).Format("2006-01-02")
			old := M{"date": oldDate, "generatedAt": iso(now.Add(-24 * time.Hour)), "symbols": []any{M{"symbol": "OLDHOT"}}}
			_ = s.store().SetShared(ctx, "public:scan:hot:v1:"+oldDate, old, publicSnapshotTTL)
			switch mode {
			case "empty":
				_ = s.store().SetShared(ctx, "public:scan:hot:v1:"+date, M{"date": date, "generatedAt": iso(now), "symbols": []any{}}, publicSnapshotTTL)
			case "expired":
				old["generatedAt"] = iso(now.Add(-publicSnapshotTTL))
				_ = s.store().SetShared(ctx, "public:scan:hot:v1:"+oldDate, old, publicSnapshotTTL)
			case "invalid":
				_ = s.store().SetShared(ctx, "public:scan:hot:v1:"+date, M{"date": date, "generatedAt": iso(now), "symbols": []any{M{"symbol": "BAD SPACE"}, M{"symbol": "BRK.B"}, M{"symbol": "BRK-B"}}}, publicSnapshotTTL)
			case "bounded":
				symbols := []any{}
				for i := 0; i < 20; i++ {
					symbols = append(symbols, M{"symbol": fmt.Sprintf("HOT%d", i)})
				}
				_ = s.store().SetShared(ctx, "public:scan:hot:v1:"+date, M{"date": date, "generatedAt": iso(now), "symbols": symbols}, publicSnapshotTTL)
			case "decode_failure":
				_ = s.store().SetShared(ctx, "public:scan:hot:v1:"+date, "invalid list", publicSnapshotTTL)
			}
			got := s.scanHotSymbols(ctx)
			want := 1
			if mode == "empty" || mode == "expired" || mode == "decode_failure" {
				want = 0
			}
			if mode == "bounded" {
				want = 12
			}
			if len(got) != want {
				t.Fatal(mode, got)
			}
			if mode == "invalid" && got[0] != "BRK-B" {
				t.Fatal(got)
			}
		})
	}
	previous := marketLocation
	marketLocation = nil
	defer func() { marketLocation = previous }()
	s, _ := testService(t, nil)
	if got := s.scanHotSymbols(context.Background()); len(got) != 0 {
		t.Fatal(got)
	}
}
