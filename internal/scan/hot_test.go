package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"kairotrade/internal/core"
)

type hotFixture struct {
	Movers   []HotMover
	Expected []string
}

func hotInputs(t *testing.T) hotFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/hot-list.json")
	if err != nil {
		t.Fatal(err)
	}
	var f hotFixture
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}
func TestHotRankingFixture(t *testing.T) {
	f := hotInputs(t)
	got := SelectHot(f.Movers)
	if len(got) != HotMaxSymbols {
		t.Fatal(got)
	}
	for i, item := range got {
		if item.Symbol != f.Expected[i] {
			t.Fatal(i, item, f.Expected)
		}
		if item.Reason != "gap" || item.GapPct == nil {
			t.Fatal(item)
		}
	}
	if *got[0].GapPct != -10 || *got[1].GapPct != 10 {
		t.Fatal(got[:2])
	}
	for _, m := range []HotMover{{Symbol: "ZERO"}, {Symbol: "LOW", PreviousClose: 1, PreviousDollarVolume: 30e6, Price: 5, Volume: 100, DollarVolume: 500}, {Symbol: "NOVOLUME", PreviousClose: 10, PreviousDollarVolume: 30e6, Price: 15, DollarVolume: 500}, {Symbol: "SMALLGAP", PreviousClose: 10, PreviousDollarVolume: 30e6, Price: 10.1, Volume: 100, DollarVolume: 1010}} {
		if len(SelectHot([]HotMover{m})) != 0 {
			t.Fatal(m)
		}
	}
	if got := SelectHot([]HotMover{{Symbol: "EDGE", PreviousClose: 2, PreviousDollarVolume: 20e6, Price: 2.06, Volume: 1, DollarVolume: 2.06}}); len(got) != 1 {
		t.Fatal(got)
	}
}

type hotFakeSource struct {
	*fakeSource
	movers []HotMover
	err    error
	calls  int
	before func()
	wait   bool
}

func (f *hotFakeSource) Premarket(ctx context.Context, day time.Time) ([]HotMover, error) {
	f.calls++
	if f.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.before != nil {
		f.before()
	}
	return f.movers, f.err
}
func hotServiceFixture(t *testing.T) (*Service, *storeFixture, *hotFakeSource) {
	s, f, base := fixtureService(t)
	source := &hotFakeSource{fakeSource: base, movers: hotInputs(t).Movers}
	s.source = source
	s.now = func() time.Time { return local(t, "2026-11-12", "09:00") }
	r := sampleRun(t)
	f.history = []Run{r}
	return s, f, source
}

func TestHotSlots(t *testing.T) {
	for _, tc := range []struct {
		date, clock string
		want        bool
	}{{"2026-11-12", "08:59", false}, {"2026-11-12", "09:00", true}, {"2026-11-12", "09:29", true}, {"2026-11-12", "09:30", false}, {"2026-11-27", "09:00", true}, {"2026-11-26", "09:00", false}, {"2026-11-14", "09:00", false}} {
		slots := DueSlots(local(t, tc.date, tc.clock))
		if tc.want {
			if len(slots) != 1 || slots[0].Phase != "premarket" || slots[0].At.Format("15:04") != "09:00" {
				t.Fatal(tc, slots)
			}
		} else if len(slots) != 0 {
			t.Fatal(tc, slots)
		}
	}
}
func TestHotWorkerAndCLIServicePaths(t *testing.T) {
	s, f, source := hotServiceFixture(t)
	ctx := context.Background()
	day, _ := ParseDate("2026-11-12")
	list, err := s.BuildHot(ctx, day)
	if err != nil || list.Date != "2026-11-12" || len(list.Symbols) != 12 || list.Symbols[11].Symbol != "UP10" {
		t.Fatal(list, err)
	}
	if hit, _ := f.app.Cache.Get(ctx, hotKey(list.Date), nil); hit || f.saved != nil {
		t.Fatal("dry run published")
	}
	s.refresh(ctx)
	s.refresh(ctx)
	if source.calls != 2 {
		t.Fatal(source.calls)
	}
	f.app.Cache.Delete(ctx, "public:scan:done:v1:2026-11-12:premarket")
	s.refresh(ctx)
	if source.calls != 2 {
		t.Fatal("lost done marker reran", source.calls)
	}
	f.app.Cache.Delete(ctx, hotKey(list.Date))
	f.app.Cache.Delete(ctx, "public:scan:done:v1:2026-11-12:premarket")
	token, _, _ := f.app.Cache.Acquire(ctx, "public:scan:execution:v1", time.Minute)
	s.refresh(ctx)
	if _, err = s.ExecuteHot(ctx, day); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	f.app.Cache.Release(ctx, "public:scan:execution:v1", token)
	source.err = ErrUnavailable
	s.refresh(ctx)
	if hit, _ := f.app.Cache.Get(ctx, hotKey(list.Date), nil); hit {
		t.Fatal("failed provider published")
	}
	source.err = nil
	if _, err = s.ExecuteHot(ctx, day); err != nil {
		t.Fatal(err)
	}
	f.app.Env["SUPABASE_URL"] = ""
	if got, err := s.BuildHot(ctx, day); err != nil || len(got.Symbols) != 12 {
		t.Fatal(got, err)
	}
	s.source = &fakeSource{}
	if _, err = s.BuildHot(ctx, day); err == nil {
		t.Fatal("source lacks premarket")
	}
	s.source = source
	f.app.Env["FINNHUB_API_KEY"] = ""
	s.refresh(ctx)
	if _, err = s.ExecuteHot(ctx, day); err == nil {
		t.Fatal("unset key")
	}
}
func TestHotAPIReadFallbackEmptyAndGuestAccess(t *testing.T) {
	s, f, _ := hotServiceFixture(t)
	response := func(method string) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		s.Register(mux)
		w := httptest.NewRecorder()
		core.Handler(f.app, mux).ServeHTTP(w, httptest.NewRequest(method, "/api/hot", nil))
		return w
	}
	if w := response("GET"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"symbols":[]}` {
		t.Fatal(w.Code, w.Body.String())
	}
	list := HotList{Date: "2026-11-11", GeneratedAt: s.now().Add(-24 * time.Hour), Symbols: []HotSymbol{{Symbol: "TTEK", Reason: "gap"}}}
	f.app.Cache.SetShared(context.Background(), hotKey(list.Date), list, HotListTTL)
	if w := response("GET"); w.Code != 200 || !strings.Contains(w.Body.String(), `"date":"2026-11-11"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := response("HEAD"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := response("POST"); w.Code == 200 {
		t.Fatal("public mutation")
	}
	list.Date = "2026-11-12"
	list.GeneratedAt = s.now()
	list.Symbols = nil
	f.app.Cache.SetShared(context.Background(), hotKey(list.Date), list, HotListTTL)
	if w := response("GET"); !strings.Contains(w.Body.String(), `"symbols":[]`) || !strings.Contains(w.Body.String(), `"date":"2026-11-12"`) {
		t.Fatal(w.Body.String())
	}
	list.GeneratedAt = s.now().Add(-4 * 24 * time.Hour)
	f.app.Cache.SetShared(context.Background(), hotKey(list.Date), list, HotListTTL)
	f.app.Cache.Delete(context.Background(), hotKey("2026-11-11"))
	if w := response("GET"); strings.TrimSpace(w.Body.String()) != `{"symbols":[]}` {
		t.Fatal(w.Body.String())
	}
	f.app.Cache.SetShared(context.Background(), hotKey("2026-11-12"), "bad", HotListTTL)
	if w := response("GET"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"symbols":[]}` {
		t.Fatal(w.Code, w.Body.String())
	}
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.hotUnavailableOnce = sync.Once{}
	f.app.Env["FINNHUB_API_KEY"] = ""
	response("GET")
	response("GET")
	if strings.Count(logs.String(), "hot_list_unavailable") != 1 {
		t.Fatal(logs.String())
	}
}

func TestHotServiceFailurePaths(t *testing.T) {
	for _, mode := range []string{"provider", "no_database", "write", "canceled", "closed_day"} {
		t.Run(mode, func(t *testing.T) {
			s, f, source := hotServiceFixture(t)
			day, _ := ParseDate("2026-11-12")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "provider":
				source.err = ErrUnavailable
			case "no_database":
				f.fail = true
			case "write":
				source.before = func() { f.app.Cache.Close() }
			case "canceled":
				cancel()
			case "closed_day":
				day, _ = ParseDate("2028-01-01")
			}
			list, err := s.ExecuteHot(ctx, day)
			if mode == "no_database" {
				if err != nil || len(list.Symbols) != 12 || f.calls != 0 {
					t.Fatal(list, err)
				}
			} else if err == nil {
				t.Fatal(mode, list)
			}
		})
	}
}

func TestPremarketDataUsesExtendedHoursAndDelayedVolume(t *testing.T) {
	for _, mode := range []string{"snapshot", "fallback", "stale_trade", "future_trade", "missing_vwap", "no_volume", "bad_bar", "duplicate", "provider"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := dataFixture(t, false)
			d.now = func() time.Time { return local(t, "2026-11-12", "09:00") }
			d.pace = func(context.Context) error { return nil }
			d.sleep = func(context.Context, time.Duration) error { return nil }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("feed") == "iex" {
					t.Error("wrong feed")
				}
				switch r.URL.Path {
				case "/v1/corporate-actions":
					fmt.Fprint(w, `{"corporate_actions":{}}`)
				case "/v2/stocks/snapshots":
					if mode == "fallback" {
						w.WriteHeader(403)
						return
					}
					at := "2026-11-12T13:45:00Z"
					if mode == "future_trade" {
						at = "2026-11-12T13:46:00Z"
					}
					if mode == "stale_trade" {
						at = "2026-11-11T21:00:00Z"
					}
					fmt.Fprintf(w, `{"TTEK":{"latestTrade":{"p":11,"t":%q}}}`, at)
				case "/v2/stocks/bars":
					if mode == "provider" {
						w.WriteHeader(503)
						return
					}
					if q.Get("timeframe") == "1Day" {
						fmt.Fprint(w, `{"bars":{"TTEK":[{"t":"2026-11-11T05:00:00Z","o":10,"h":11,"l":9,"c":10,"v":3000000,"vw":10}]}}`)
						return
					}
					if q.Get("start") != "2026-11-12T09:00:00Z" || q.Get("end") != "2026-11-12T13:43:59Z" || q.Get("feed") != "sip" {
						t.Error(q)
					}
					bars := []Bar{{Time: time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC), Open: 10, High: 11, Low: 9, Close: 10.4, Volume: 1000, VWAP: 10.2}}
					switch mode {
					case "missing_vwap":
						bars[0].VWAP = 0
					case "no_volume":
						bars[0].Volume = 0
					case "bad_bar":
						bars[0].Open = 0
					case "duplicate":
						bars = append(bars, bars[0])
					}
					// Future complete intervals and regular-session prints cannot affect the pre-market list.
					bars = append(bars, Bar{Time: time.Date(2026, 11, 12, 14, 30, 0, 0, time.UTC), Open: 90, High: 100, Low: 80, Close: 99, Volume: 1e6, VWAP: 90})
					json.NewEncoder(w).Encode(map[string]any{"bars": map[string]any{"TTEK": bars}})
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer server.Close()
			d.dataURL = server.URL
			day, _ := ParseDate("2026-11-12")
			movers, err := d.Premarket(context.Background(), day)
			if mode == "provider" {
				if err == nil || len(movers) != 0 {
					t.Fatal(movers, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "missing_vwap" || mode == "no_volume" || mode == "bad_bar" || mode == "duplicate" {
				if len(movers) != 0 {
					t.Fatal(movers)
				}
				return
			}
			want := 11.0
			if mode == "fallback" || mode == "stale_trade" || mode == "future_trade" {
				want = 10.4
			}
			if len(movers) != 1 || math.Abs(movers[0].Price-want) > 1e-12 || movers[0].Volume != 1000 || movers[0].DollarVolume != 10200 || movers[0].PreviousDollarVolume != 30e6 {
				t.Fatal(movers)
			}
		})
	}
	d, _ := dataFixture(t, false)
	d.pace = func(context.Context) error { return nil }
	for _, date := range []string{"2026-11-12", "2026-11-14"} {
		day, _ := ParseDate(date)
		if _, err := d.Premarket(context.Background(), day); err == nil {
			t.Fatal(date)
		}
	}
	d.app.Env["FINNHUB_API_KEY"] = ""
	if _, err := d.Premarket(context.Background(), d.now()); err == nil {
		t.Fatal("missing key")
	}
}

func TestHotWorkerDeadlinePrecedesTheOpen(t *testing.T) {
	s, f, source := hotServiceFixture(t)
	s.now = func() time.Time { return local(t, "2026-11-12", "09:29").Add(59 * time.Second) }
	source.wait = true
	s.refresh(context.Background())
	if source.calls != 1 {
		t.Fatal(source.calls)
	}
	if hit, _ := f.app.Cache.Get(context.Background(), hotKey("2026-11-12"), nil); hit {
		t.Fatal("timed-out premarket published")
	}
}
