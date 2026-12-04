package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func translationPayload(r *http.Request) []any {
	var body, input M
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &body)
	_ = json.Unmarshal([]byte(str(obj(arr(body["messages"])[1])["content"])), &input)
	return arr(input["articles"])
}
func translationReply(articles []any, english bool) *http.Response {
	out := []any{}
	for _, raw := range articles {
		title := "公司更新"
		if english {
			title = "English company update"
		}
		out = append(out, M{"id": obj(raw)["id"], "title": title, "description": ""})
	}
	content, _ := json.Marshal(M{"articles": out})
	return jsonResponse(M{"choices": []any{M{"finish_reason": "stop", "message": M{"content": string(content)}}}})
}
func isolationInput() []any {
	out := []any{}
	for i := 0; i < 12; i++ {
		title := fmt.Sprintf("Story %d update", i)
		if i == 0 {
			title = "Poison update"
		}
		out = append(out, M{"title": title, "description": "", "url": fmt.Sprintf("https://example.com/story/%d", i)})
	}
	return out
}

func TestTranslationProviderTimeoutPreservesLadder(t *testing.T) {
	redis := miniredis.RunT(t)
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	calls := 0
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return translationReply(translationPayload(r), true), nil
	})
	cache := core.NewCache("redis://" + redis.Addr())
	defer cache.Close()
	s.app.Cache = cache
	s.app.Env["DEEPSEEK_API_KEY"] = "test"
	s.now = func() time.Time { return now }
	s.translator.timeout = 5 * time.Millisecond
	input := []any{M{"title": "Company update", "description": "", "url": "https://example.com/history"}}
	key := s.translator.contentKey(normalizeArticles(input)[0])
	_ = cache.Set(context.Background(), key, M{"version": 2, "status": "unavailable", "failures": 5, "isolated": true, "expiresAt": now.Add(-time.Minute).UnixMilli()}, 24*time.Hour)
	v := awaitSettledTranslation(t, s.translator, input)
	if v["translationReason"] != "TRANSLATION_TIMEOUT" {
		t.Fatal(v)
	}
	var saved M
	_, _ = cache.Get(context.Background(), key, &saved)
	if n(saved["failures"]) != 5 || saved["isolated"] != true {
		t.Fatalf("provider timeout erased history: %v", saved)
	}
	now = now.Add(2 * time.Minute)
	redis.FastForward(2 * time.Minute)
	_ = awaitSettledTranslation(t, newNewsTranslator(s), input)
	_, _ = cache.Get(context.Background(), key, &saved)
	if n(saved["failures"]) != 6 || time.UnixMilli(int64(n(saved["expiresAt"]))).Sub(now) != 320*time.Minute || calls != 2 {
		t.Fatal(saved, calls)
	}
}

func TestTranslationProviderFormatFaultDoesNotBookArticles(t *testing.T) {
	for _, kind := range []string{"choices", "shape"} {
		t.Run(kind, func(t *testing.T) {
			redis := miniredis.RunT(t)
			now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
			recovered := false
			calls := 0
			s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
				calls++
				input := translationPayload(r)
				if recovered {
					return translationReply(input, false), nil
				}
				if kind == "choices" {
					return jsonResponse(M{"choices": []any{}}), nil
				}
				return jsonResponse(M{"choices": []any{M{"message": M{"content": `{"wrong":[]}`}}}}), nil
			})
			cache := core.NewCache("redis://" + redis.Addr())
			defer cache.Close()
			s.app.Cache = cache
			s.app.Env["DEEPSEEK_API_KEY"] = "test"
			s.now = func() time.Time { return now }
			input := isolationInput()
			for range 90 {
				_ = awaitSettledTranslation(t, newNewsTranslator(s), input)
				for _, a := range normalizeArticles(input) {
					var saved M
					_, _ = cache.Get(context.Background(), s.translator.contentKey(a), &saved)
					if n(saved["failures"]) != 0 || time.UnixMilli(int64(n(saved["expiresAt"]))).After(now.Add(time.Minute)) {
						t.Fatalf("provider fault booked article: %v", saved)
					}
				}
				now = now.Add(2 * time.Minute)
				redis.FastForward(2 * time.Minute)
			}
			recovered = true
			if v := awaitSettledTranslation(t, newNewsTranslator(s), input); v["translationStatus"] != "translated" || calls != 91 {
				t.Fatal(v, calls)
			}
		})
	}
}

func TestTranslationPoisonBatchIsolatesWithoutBlockingFreshArticles(t *testing.T) {
	for _, kind := range []string{"empty", "nonstring", "long", "nonjson", "filter", "emptylist"} {
		t.Run(kind, func(t *testing.T) {
			redis := miniredis.RunT(t)
			now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
			poisonCalls := 0
			batchSizes := []int{}
			s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
				input := translationPayload(r)
				batchSizes = append(batchSizes, len(input))
				for _, raw := range input {
					if obj(raw)["title"] == "Poison update" {
						poisonCalls++
						var content any = ""
						finish := "stop"
						switch kind {
						case "emptylist":
							content = `{"articles":[]}`
						case "nonstring":
							content = 42
						case "long":
							content = strings.Repeat("a", 20001)
						case "nonjson":
							content = "not json"
						case "filter":
							finish = "content_filter"
						}
						return jsonResponse(M{"choices": []any{M{"finish_reason": finish, "message": M{"content": content}}}}), nil
					}
				}
				return translationReply(input, false), nil
			})
			cache := core.NewCache("redis://" + redis.Addr())
			defer cache.Close()
			s.app.Cache = cache
			s.app.Env["DEEPSEEK_API_KEY"] = "test"
			s.now = func() time.Time { return now }
			input := isolationInput()
			_ = awaitSettledTranslation(t, s.translator, input)
			for _, a := range normalizeArticles(input) {
				var saved M
				_, _ = cache.Get(context.Background(), s.translator.contentKey(a), &saved)
				if n(saved["failures"]) != 0 {
					t.Fatalf("ambiguous batch booked article: %v", saved)
				}
			}
			now = now.Add(2 * time.Minute)
			redis.FastForward(2 * time.Minute)
			fresh := M{"title": "Fresh update", "description": "", "url": "https://example.com/fresh"}
			mixed := append([]any{fresh}, input...)
			v := hydrateTranslationSlot(newNewsTranslator(s), mixed)
			if obj(arr(v["articles"])[0])["translation_status"] != "translated" {
				t.Fatal("new article blocked during isolation", v)
			}
			now = now.Add(2 * time.Minute)
			redis.FastForward(2 * time.Minute)
			v = awaitSettledTranslation(t, newNewsTranslator(s), input)
			good := 0
			for _, raw := range arr(v["articles"]) {
				if obj(raw)["translation_status"] == "translated" {
					good++
				}
			}
			if good != 11 || poisonCalls != 2 {
				t.Fatal("isolation failed", good, poisonCalls, v)
			}
			for _, size := range batchSizes[1:] {
				if size != 1 {
					t.Fatal("retry was not isolated", batchSizes)
				}
			}
			if kind == "filter" {
				for range 720 {
					now = now.Add(2 * time.Minute)
					redis.FastForward(2 * time.Minute)
					_ = awaitSettledTranslation(t, newNewsTranslator(s), input[:1])
				}
				first := poisonCalls
				for range 720 {
					now = now.Add(2 * time.Minute)
					redis.FastForward(2 * time.Minute)
					_ = awaitSettledTranslation(t, newNewsTranslator(s), input[:1])
				}
				if first != 10 || poisonCalls-first != 4 {
					t.Fatal("poison rebilled too often", first, poisonCalls-first)
				}
			}
		})
	}
}

func TestTranslationIsolationResumesAfterBudgetBeforeFreshNews(t *testing.T) {
	redis := miniredis.RunT(t)
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	sizes := []int{}
	titles := []string{}
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		input := translationPayload(r)
		sizes = append(sizes, len(input))
		titles = append(titles, str(obj(input[0])["title"]))
		if len(input) > 1 || obj(input[0])["title"] == "Poison update" {
			if len(input) == 1 {
				select {
				case <-time.After(5100 * time.Millisecond):
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			return jsonResponse(M{"choices": []any{M{"message": M{"content": ""}}}}), nil
		}
		return translationReply(input, false), nil
	})
	cache := core.NewCache("redis://" + redis.Addr())
	defer cache.Close()
	s.app.Cache = cache
	s.app.Env["DEEPSEEK_API_KEY"] = "test"
	s.now = func() time.Time { return now }
	input := isolationInput()
	_ = awaitSettledTranslation(t, s.translator, input)
	now = now.Add(2 * time.Minute)
	redis.FastForward(2 * time.Minute)
	translator := newNewsTranslator(s)
	work := []translationItem{}
	for _, a := range normalizeArticles(input) {
		work = append(work, translationItem{translator.contentKey(a), a})
	}
	translator.hydrate(work)
	if len(sizes) != 2 {
		t.Fatal("isolation exceeded remaining budget", sizes)
	}
	for _, item := range work[1:] {
		if hit, _ := cache.Get(context.Background(), item.key+":isolate", nil); !hit {
			t.Fatal("deferred isolation lost marker")
		}
		if translator.local[item.key]["status"] != "pending" {
			t.Fatal(translator.local[item.key])
		}
	}
	now = now.Add(2 * time.Minute)
	redis.FastForward(2 * time.Minute)
	fresh := M{"title": "Fresh update", "description": "", "url": "https://example.com/budget-fresh"}
	v := awaitSettledTranslation(t, newNewsTranslator(s), append([]any{fresh}, input...))
	if obj(arr(v["articles"])[0])["translation_status"] != "translated" || titles[2] != "Fresh update" {
		t.Fatal("fresh news waited behind isolation", v, titles)
	}
	v = awaitSettledTranslation(t, newNewsTranslator(s), input)
	good := 0
	for _, a := range arr(v["articles"]) {
		if obj(a)["translation_status"] == "translated" {
			good++
		}
	}
	if good != 11 {
		t.Fatal(good, v)
	}
}

func TestTranslationIsolationStopsOnCacheDisconnect(t *testing.T) {
	redis := miniredis.RunT(t)
	calls := 0
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls++
		redis.SetError("ERR cache unavailable")
		return translationReply(translationPayload(r), false), nil
	})
	cache := core.NewCache("redis://" + redis.Addr())
	defer cache.Close()
	s.app.Cache = cache
	s.app.Env["DEEPSEEK_API_KEY"] = "test"
	input := isolationInput()[1:4]
	for _, a := range normalizeArticles(input) {
		_ = cache.Set(context.Background(), s.translator.contentKey(a)+":isolate", true, time.Hour)
	}
	_ = awaitSettledTranslation(t, s.translator, input)
	if calls != 1 {
		t.Fatalf("cache disconnected after first result, but made %d paid calls", calls)
	}
}

func TestTranslationPoisonRemainsIsolatedAfterBackoff(t *testing.T) {
	redis := miniredis.RunT(t)
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	sizes := []int{}
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		input := translationPayload(r)
		sizes = append(sizes, len(input))
		for _, raw := range input {
			if obj(raw)["title"] == "Poison update" {
				return jsonResponse(M{"choices": []any{M{"message": M{"content": ""}}}}), nil
			}
		}
		return translationReply(input, false), nil
	})
	cache := core.NewCache("redis://" + redis.Addr())
	defer cache.Close()
	s.app.Cache = cache
	s.app.Env["DEEPSEEK_API_KEY"] = "test"
	s.now = func() time.Time { return now }
	input := isolationInput()[:2]
	_ = awaitSettledTranslation(t, s.translator, input)
	now = now.Add(2 * time.Minute)
	redis.FastForward(2 * time.Minute)
	_ = hydrateTranslationSlot(newNewsTranslator(s), input)
	now = now.Add(10 * time.Minute)
	redis.FastForward(10 * time.Minute)
	fresh := M{"title": "Fresh update", "description": "", "url": "https://example.com/after-backoff"}
	v := awaitSettledTranslation(t, newNewsTranslator(s), []any{input[0], fresh})
	if obj(arr(v["articles"])[1])["translation_status"] != "translated" {
		t.Fatal("poison rejoined fresh batch", sizes, v)
	}
	for _, size := range sizes[1:] {
		if size != 1 {
			t.Fatal("known poison was rebatched", sizes)
		}
	}
}
