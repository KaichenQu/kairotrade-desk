package market

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func awaitSettledTranslation(t *testing.T, translator *newsTranslator, input []any) M {
	t.Helper()
	v := awaitTranslation(t, translator, input)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		translator.mu.Lock()
		busy := len(translator.inflight) != 0
		translator.mu.Unlock()
		if !busy {
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("translation cache write did not settle")
	return nil
}

func TestTranslationRejectionsBackOffWithoutBlockingNewArticles(t *testing.T) {
	for _, reason := range []string{"NOT_CHINESE", "UNSAFE_CONTENT", "ID_MISMATCH", "RESPONSE_FORMAT"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel() // each reason has its own store and clock; the waits are real time
			redis := miniredis.RunT(t)
			now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
			stuckCalls, newCalls := 0, 0
			s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
				var body, input M
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &body)
				_ = json.Unmarshal([]byte(str(obj(arr(body["messages"])[1])["content"])), &input)
				values := []any{}
				for _, raw := range arr(input["articles"]) {
					a := obj(raw)
					v := M{"id": a["id"], "title": "公司营收增长5%", "description": "公司利润在2026年增长5%。"}
					if strings.HasPrefix(str(a["title"]), "Company") {
						stuckCalls++
						switch reason {
						case "NOT_CHINESE":
							v["title"] = "Company revenue increases 5%"
						case "UNSAFE_CONTENT":
							v["title"] = "<img>公司营收增长5%"
						case "ID_MISMATCH":
							v["id"] = "unknown"
						case "RESPONSE_FORMAT":
							delete(v, "title")
						}
					} else {
						newCalls++
					}
					values = append(values, v)
				}
				content, _ := json.Marshal(M{"articles": values})
				return jsonResponse(M{"choices": []any{M{"message": M{"content": string(content)}, "finish_reason": "stop"}}}), nil
			})
			cache := pipeCache(redis)
			defer cache.Close()
			s.app.Cache = cache
			s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
			s.now = func() time.Time { return now }
			settled := func(translator *newsTranslator, input []any) M { return awaitSettledTranslation(t, translator, input) }
			stuck := newsInput()
			if v := settled(s.translator, stuck); v["translationReason"] != reason {
				t.Fatal(v)
			}
			article := normalizeArticles(stuck)[0]
			entry := s.translator.local[s.translator.contentKey(article)]
			if ttl := time.UnixMilli(int64(n(entry["expiresAt"]))).Sub(now); ttl != 10*time.Minute {
				t.Fatalf("initial rejection TTL=%v, want 10m", ttl)
			}
			// A later category in the same slot must acquire the lease after validation rejection.
			fresh := newsInput()
			obj(fresh[0])["title"] = "New company revenue increases 5%"
			if v := settled(s.translator, fresh); v["translationStatus"] != "translated" || newCalls != 1 {
				t.Fatalf("later category: %v new=%d", v, newCalls)
			}
			advance := func(d time.Duration) { now = now.Add(d); redis.FastForward(d) }
			// A new article sharing the stuck article's next batch must still translate.
			advance(2 * time.Minute)
			sameCategory := newsInput()
			obj(sameCategory[0])["title"] = "Another company revenue increases 5%"
			input := append(stuck, sameCategory...)
			translator := newNewsTranslator(s)
			v := settled(translator, input)
			if stuckCalls != 1 || newCalls != 2 || obj(arr(v["articles"])[1])["translation_status"] != "translated" {
				t.Fatalf("same category: %v stuck=%d new=%d", v, stuckCalls, newCalls)
			}
			// Poll every two minutes for a day, recreating the translator to exercise shared caching.
			for range 718 {
				advance(2 * time.Minute)
				v = settled(newNewsTranslator(s), stuck)
				if v["translationReason"] != reason {
					t.Fatal(v)
				}
			}
			if stuckCalls != 9 {
				t.Fatalf("stuck article billed %d times/day, want 9", stuckCalls)
			}
			for range 720 {
				advance(2 * time.Minute)
				_ = settled(newNewsTranslator(s), stuck)
			}
			if stuckCalls != 13 {
				t.Fatalf("second day billed %d times, want 4", stuckCalls-9)
			}
			if _, acquired, err := cache.Acquire(context.Background(), translator.lockKey(), time.Second); err != nil || !acquired {
				t.Fatalf("validation failure held shared lease: %v %v", acquired, err)
			}
		})
	}
}

func TestTranslationProviderFormatRecoversNextSlot(t *testing.T) {
	redis := miniredis.RunT(t)
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	calls := 0
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResponse(M{"choices": []any{}}), nil
		}
		return modelTranslation(r, false)
	})
	cache := pipeCache(redis)
	defer cache.Close()
	s.app.Cache = cache
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	s.now = func() time.Time { return now }
	if v := awaitSettledTranslation(t, s.translator, newsInput()); v["translationReason"] != "RESPONSE_FORMAT" {
		t.Fatal(v)
	}
	now = now.Add(2 * time.Minute)
	redis.FastForward(2 * time.Minute)
	if v := awaitSettledTranslation(t, newNewsTranslator(s), newsInput()); v["translationStatus"] != "translated" || calls != 2 {
		t.Fatal(v, calls)
	}
}

func TestTranslationBatchFailurePreservesCachedRejection(t *testing.T) {
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	submitted := 0
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		var body, input M
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_ = json.Unmarshal([]byte(str(obj(arr(body["messages"])[1])["content"])), &input)
		submitted = len(arr(input["articles"]))
		if str(obj(arr(input["articles"])[0])["title"]) == "Company revenue increases 5%" {
			content, _ := json.Marshal(M{"articles": []any{M{"id": obj(arr(input["articles"])[0])["id"], "description": ""}}})
			return jsonResponse(M{"choices": []any{M{"message": M{"content": string(content)}}}}), nil
		}
		return jsonResponse(M{"choices": []any{}}), nil
	})
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	s.now = func() time.Time { return now }
	stuck := newsInput()
	_ = awaitSettledTranslation(t, s.translator, stuck)
	key := s.translator.contentKey(normalizeArticles(stuck)[0])
	var before M
	_, _ = s.app.Cache.Get(context.Background(), key, &before)
	now = now.Add(2 * time.Minute)
	fresh := newsInput()
	obj(fresh[0])["title"] = "New company revenue increases 5%"
	_ = awaitSettledTranslation(t, newNewsTranslator(s), append(stuck, fresh...))
	var after M
	_, _ = s.app.Cache.Get(context.Background(), key, &after)
	if submitted != 1 {
		t.Fatalf("only fresh article should be sent, got %d", submitted)
	}
	if n(after["failures"]) != n(before["failures"]) || n(after["expiresAt"]) != n(before["expiresAt"]) {
		t.Fatalf("cached rejection changed without a paid attempt: before=%v after=%v", before, after)
	}
}
