package market

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func article(url string) M { return M{"url": url, "title": "标题 " + url} }

func TestNewsUpdateSendsOnlyNewArticles(t *testing.T) {
	first := M{"articles": []any{article("https://a.example/1")}, "fetchedAt": 1.0}
	if event, data := newsUpdate(nil, first); event != "snapshot" || data == nil {
		t.Fatal("first send must be a snapshot", event)
	}
	if event, _ := newsUpdate(first, first); event != "" {
		t.Fatal("an unchanged snapshot must not emit", event)
	}
	next := M{"articles": []any{article("https://a.example/3"), article("https://a.example/2"), article("https://a.example/1")}, "fetchedAt": 2.0}
	event, data := newsUpdate(first, next)
	added := arr(data["articles"])
	if event != "news" || len(added) != 2 || str(obj(added[0])["url"]) != "https://a.example/3" || data["fetchedAt"] != 2.0 {
		t.Fatal("additions must be sent newest first and alone", event, data)
	}
	retitled := M{"articles": []any{M{"url": "https://a.example/1", "title": "译好的标题"}}}
	if event, _ := newsUpdate(first, retitled); event != "snapshot" {
		t.Fatal("a changed article must resend the snapshot", event)
	}
}

func TestLoadNewsDedupesByURLNewestFirst(t *testing.T) {
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse([]any{
			M{"headline": "old", "url": "https://n.example/old", "datetime": 100},
			M{"headline": "new", "url": "https://n.example/new", "datetime": 300},
			M{"headline": "new again", "url": "https://n.example/new", "datetime": 200},
		}), nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "unit-news-key"
	result, err := s.loadNews(context.Background(), "general")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, a := range arr(result.Value["articles"]) {
		got = append(got, str(obj(a)["title"]))
	}
	if strings.Join(got, ",") != "new,old" {
		t.Fatal("want one row per URL, newest first", got)
	}
}

// Each category gets at most one reserved fetch per window; across a 10-minute run of minute ticks that is
// 5 windows x 4 categories = 2 calls/min, far under the 60 calls/min free tier.
func TestNewsCadenceThrottlesFinnhubCalls(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("throttle check contacted an upstream")
		return nil, nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "unit-news-key"
	clock := time.Date(2026, 10, 29, 15, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	p := providerFor(t, s, kindNews)
	if p.Cadence(clock) != 2*time.Minute {
		t.Fatal("news cadence", p.Cadence(clock))
	}
	ctx := context.Background()
	calls := 0
	for tick := 0; tick < 10; tick++ {
		clock = time.Date(2026, 10, 29, 15, tick, 0, 0, time.UTC)
		for _, id := range p.IDs(ctx) {
			for range 2 { // Two ticks landing in the same minute still reserve once.
				if release, ok := s.reservePublicItem(ctx, publicSlot(clock, p.Cadence(clock)), p, id); ok {
					calls++
					release()
				}
			}
		}
	}
	if perMinute := float64(calls) / 10; calls != 20 || perMinute > 2 {
		t.Fatal("news fetches in 10 minutes", calls)
	}
}

type newsEvents func() (string, M)

func openNewsStream(t *testing.T, ctx context.Context, target, client, acceptLanguage string) (*http.Response, newsEvents) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if client != "" {
		req.Header.Set("CF-Connecting-IP", client)
	}
	req.Header.Set("Accept-Language", acceptLanguage)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	lines := bufio.NewScanner(res.Body)
	return res, func() (string, M) {
		t.Helper()
		event := ""
		for lines.Scan() {
			line := lines.Text()
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				event = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				var data M
				if err := json.Unmarshal([]byte(v), &data); err != nil {
					t.Fatal(err)
				}
				return event, data
			}
		}
		t.Fatal("stream ended", lines.Err())
		return "", nil
	}
}

func TestNewsStreamSendsSnapshotThenNewArticles(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("stream contacted an upstream")
		return nil, nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "unit-news-key"
	var clock atomic.Int64
	clock.Store(time.Date(2026, 10, 29, 15, 0, 30, 0, time.UTC).UnixMilli())
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	s.newsBeat = 10 * time.Millisecond
	ctx := context.Background()
	p := providerFor(t, s, kindNews)
	slot := publicSlot(s.now(), newsCadence)
	window := newsCadence.Milliseconds()
	// The stored snapshot missed two windows, so the stream opens stale.
	first := article("https://a.example/1")
	first["translation_status"] = "translated"
	first["original_title"] = "Inflation cooled"
	first["original_description"] = "Core inflation fell"
	s.savePublicItem(ctx, slot-2*window, p, "general", M{"articles": []any{first}, "fetchedAt": 1}, nil)

	server := httptest.NewServer(mux)
	defer server.Close()
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	res, next := openNewsStream(t, reqCtx, server.URL+"/api/news/stream?lang=en-US", "", "zh-CN")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.StatusCode, res.Header)
	}
	event, data := next()
	if event != "snapshot" || len(arr(data["articles"])) != 1 || data["stale"] != true {
		t.Fatal("first event", event, data)
	}
	if item := obj(arr(data["articles"])[0]); item["title"] != "Inflation cooled" || item["description"] != "Core inflation fell" || item["translation_status"] != "translated" {
		t.Fatal("stream did not apply explicit English language", item)
	}
	s.savePublicItem(ctx, slot, p, "forex", M{"articles": []any{article("https://a.example/fx")}, "fetchedAt": 2}, nil)
	s.savePublicItem(ctx, slot, p, "general", M{"articles": []any{article("https://a.example/2"), first}, "fetchedAt": 2}, nil)
	event, data = next()
	if added := arr(data["articles"]); event != "news" || len(added) != 1 || str(obj(added[0])["url"]) != "https://a.example/2" || data["stale"] != false {
		t.Fatal("fresh news must carry only the new article and clear stale", event, data)
	}
	// No news for two windows: the heartbeat flips the stream to stale.
	clock.Add(2 * window)
	if event, data := next(); event != "status" || data["stale"] != true || len(data) != 1 {
		t.Fatal("status event", event, data)
	}

	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.newsFeed.mu.Lock()
		open := len(s.newsFeed.subs) + len(s.newsFeed.perClient)
		s.newsFeed.mu.Unlock()
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream kept its subscription after the client left")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNewsStreamCapsEachClientAndTheProcess(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("stream contacted an upstream")
		return nil, nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "unit-news-key"
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// httptest's peer is loopback, so CF-Connecting-IP names the client as it does behind Caddy.
	for i := range newsStreamClientLimit {
		if res, _ := openNewsStream(t, ctx, server.URL+"/api/news/stream", "203.0.113.7", ""); res.StatusCode != 200 {
			t.Fatal("stream", i, res.StatusCode)
		}
	}
	if res, _ := openNewsStream(t, ctx, server.URL+"/api/news/stream", "203.0.113.7", ""); res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Fatal("seventh stream from one client", res.StatusCode)
	}
	if res, _ := openNewsStream(t, ctx, server.URL+"/api/news/stream", "198.51.100.9", ""); res.StatusCode != 200 {
		t.Fatal("another client", res.StatusCode)
	}

	var hub newsHub
	for i := range newsStreamLimit {
		if _, _, ok := hub.subscribe("general", fmt.Sprint(i)); !ok {
			t.Fatal("refused below the process cap", i)
		}
	}
	if _, _, ok := hub.subscribe("general", "fresh-client"); ok {
		t.Fatal("streams past the process cap must be refused")
	}
}
