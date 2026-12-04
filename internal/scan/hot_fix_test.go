package scan

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func TestHotPublicCacheHeaders(t *testing.T) {
	s, f, _ := hotServiceFixture(t)
	list := HotList{Date: "2026-11-12", GeneratedAt: s.now(), Symbols: []HotSymbol{{Symbol: "TTEK", Reason: "gap"}}}
	if err := f.app.Cache.SetShared(context.Background(), hotKey(list.Date), list, HotListTTL); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"anonymous", "authorization", "cookie", "user"} {
		r := httptest.NewRequest("GET", "/api/hot", nil)
		want := "no-store"
		switch mode {
		case "anonymous":
			want = "public, max-age=300"
		case "authorization":
			r.Header.Set("Authorization", "Bearer fixture")
		case "cookie":
			r.Header.Set("Cookie", "fixture=yes")
		case "user":
			r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "fixture"}))
		}
		w := httptest.NewRecorder()
		s.getHot(w, r)
		if w.Header().Get("Cache-Control") != want || strings.Join(w.Header().Values("Vary"), ", ") != "Authorization, Cookie" {
			t.Fatal(mode, w.Header())
		}
	}
}

func TestHotEmptyFallbackIsNotCached(t *testing.T) {
	for _, mode := range []string{"no_list", "unconfigured", "cache_failure"} {
		t.Run(mode, func(t *testing.T) {
			s, f, _ := hotServiceFixture(t)
			if mode == "unconfigured" {
				f.app.Env["FINNHUB_API_KEY"] = ""
			}
			if mode == "cache_failure" {
				f.app.Cache.Close()
			}
			w := httptest.NewRecorder()
			s.getHot(w, httptest.NewRequest("GET", "/api/hot", nil))
			if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"symbols":[]}` || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code, w.Body.String(), w.Header())
			}
		})
	}
}

func TestHotExecutionLeaseAndFailureLogs(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		s, f, source := hotServiceFixture(t)
		redis := miniredis.RunT(t)
		f.app.Cache.Close()
		f.app.Cache = core.NewCache("redis://" + redis.Addr())
		defer f.app.Cache.Close()
		var logs bytes.Buffer
		f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		source.err = ErrUnavailable
		source.before = func() {
			key := fmt.Sprintf("kairotrade:cache:v1:%x", sha256.Sum256([]byte("lock:public:scan:execution:v1")))
			ttl := redis.TTL(key)
			if ttl < ComputeTimeout+HotLeaseMargin-time.Second || ttl > ComputeTimeout+HotLeaseMargin {
				t.Fatal(ttl)
			}
			// Simulate a crashed process: the lease must expire before the 09:15 retry.
			redis.FastForward(ComputeTimeout + HotLeaseMargin)
			if redis.Exists(key) {
				t.Fatal("crashed lease survived its deadline")
			}
		}
		day, _ := ParseDate("2026-11-12")
		if scheduled {
			s.refresh(context.Background())
			s.now = func() time.Time { return local(t, "2026-11-12", "09:15") }
			s.refresh(context.Background())
			if source.calls != 2 || strings.Count(logs.String(), "scan_run_failed") != 2 || strings.Count(logs.String(), "phase=premarket class=compute") != 2 || strings.Contains(logs.String(), "hot_list_unavailable") {
				t.Fatal(source.calls, logs.String())
			}
		} else if _, err := s.ExecuteHot(context.Background(), day); err == nil {
			t.Fatal("failed source succeeded")
		}
	}
}

func TestHotSplitExDateFilterAndRetries(t *testing.T) {
	for _, mode := range []string{"splits", "other_date", "pagination", "provider", "transient"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := dataFixture(t, false)
			d.pace = func(context.Context) error { return nil }
			d.sleep = func(context.Context, time.Duration) error { return nil }
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				q := r.URL.Query()
				if r.URL.Path != "/v1/corporate-actions" || q.Get("symbols") != "DOWN,UP00,UP01,UP02,UP03,UP04,UP05,UP06,UP07,UP08,UP09,UP10" || q.Get("types") != "forward_split,reverse_split" || q.Get("start") != "2026-08-14" || q.Get("end") != "2026-11-19" || q.Get("data_quality") != "all" {
					t.Error(r.URL)
				}
				if mode == "transient" && calls == 1 {
					w.WriteHeader(503)
					return
				}
				if mode == "provider" {
					w.WriteHeader(403)
					return
				}
				date, next := "2026-11-12", ""
				if mode == "other_date" {
					date = "2026-11-11"
				}
				if mode == "pagination" {
					next = "more"
				}
				fmt.Fprintf(w, `{"corporate_actions":{"forward_splits":[{"symbol":"DOWN","ex_date":%q,"process_date":"2026-11-11"}],"reverse_splits":[{"symbol":"OLD","new_symbol":"UP00","ex_date":%q}]},"next_page_token":%q}`, date, date, next)
			}))
			defer server.Close()
			d.dataURL = server.URL
			day, _ := ParseDate("2026-11-12")
			movers, err := d.withoutSplitMovers(context.Background(), day, hotInputs(t).Movers)
			got := SelectHot(movers)
			wantCalls := 1
			if mode == "transient" {
				wantCalls = 2
			}
			if calls != wantCalls {
				t.Fatal(calls)
			}
			if mode == "provider" || mode == "pagination" {
				if err == nil || scanFailureClass(err) != "corporate_actions" {
					t.Fatal("incomplete verification succeeded or lacked dependency class", err)
				}
				if mode == "provider" {
					s, f, source := hotServiceFixture(t)
					var logs bytes.Buffer
					f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
					source.err = err
					s.refresh(context.Background())
					if !strings.Contains(logs.String(), "scan_run_failed") || !strings.Contains(logs.String(), "phase=premarket class=corporate_actions") {
						t.Fatal(logs.String())
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := 10
			if mode == "other_date" {
				want = 12
			}
			if len(got) != want {
				t.Fatal(got)
			}
			if mode == "splits" && got[0].Symbol != "UP01" {
				t.Fatal(got)
			}
		})
	}
	d, _ := dataFixture(t, false)
	day, _ := ParseDate("2026-11-12")
	if out, err := d.withoutSplitMovers(context.Background(), day, nil); err != nil || len(out) != 0 {
		t.Fatal(out, err)
	}
	d.pace = func(context.Context) error { return context.Canceled }
	if _, err := d.withoutSplitMovers(context.Background(), day, hotInputs(t).Movers); err == nil {
		t.Fatal("ignored pace cancellation")
	}
}
