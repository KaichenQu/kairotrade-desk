package market

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func TestTranslationAmbiguousSingletonStopsRun(t *testing.T) {
	for _, form := range []string{"content", "articles", "item"} {
		t.Run(form, func(t *testing.T) {
			redis := miniredis.RunT(t)
			now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
			calls := 0
			s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
				calls++
				input := translationPayload(r)
				content := ""
				if form == "articles" {
					content = `{"articles":[]}`
				}
				if form == "item" {
					raw, _ := json.Marshal(M{"articles": []any{M{"id": obj(input[0])["id"]}}})
					content = string(raw)
				}
				return jsonResponse(M{"choices": []any{M{"message": M{"content": content}}}}), nil
			})
			cache := core.NewCache("redis://" + redis.Addr())
			defer cache.Close()
			s.app.Cache = cache
			s.app.Env["DEEPSEEK_API_KEY"] = "test"
			s.now = func() time.Time { return now }
			work := []translationItem{}
			for _, a := range normalizeArticles(isolationInput()[:3]) {
				item := translationItem{s.translator.contentKey(a), a}
				work = append(work, item)
				_ = cache.Set(context.Background(), item.key+":isolate", true, time.Hour)
			}
			for run := 1; run <= 3; run++ {
				translator := newNewsTranslator(s)
				before := calls
				translator.hydrate(work)
				if calls-before != 1 {
					t.Fatalf("run %d paid for %d ambiguous singletons, want 1", run, calls-before)
				}
				booked := 0
				for _, item := range work {
					var value M
					_, _ = cache.Get(context.Background(), item.key, &value)
					if n(value["failures"]) > 0 {
						booked++
					}
				}
				if booked != run {
					t.Fatalf("run %d booked %d articles", run, booked)
				}
				for _, item := range work[run:] {
					if translator.local[item.key]["status"] != "pending" {
						t.Fatal("remaining singleton was not deferred", translator.local[item.key])
					}
					if hit, _ := cache.Get(context.Background(), item.key+":isolate", nil); !hit {
						t.Fatal("deferred marker lost")
					}
				}
				now = now.Add(2 * time.Minute)
				redis.FastForward(2 * time.Minute)
			}

		})
	}
}
func TestTranslationLaterGroupReservesCacheTime(t *testing.T) {
	redis := miniredis.RunT(t)
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	calls := 0
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			select {
			case <-time.After(3100 * time.Millisecond):
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return translationReply(translationPayload(r), false), nil
	})
	cache := core.NewCache("redis://" + redis.Addr())
	defer cache.Close()
	s.app.Cache = cache
	s.app.Env["DEEPSEEK_API_KEY"] = "test"
	s.now = func() time.Time { return now }
	work := []translationItem{}
	for i, a := range normalizeArticles(isolationInput()[1:4]) {
		item := translationItem{s.translator.contentKey(a), a}
		work = append(work, item)
		if i > 0 {
			_ = cache.Set(context.Background(), item.key+":isolate", true, time.Hour)
		}
	}
	s.translator.hydrate(work)
	if calls != 1 {
		t.Fatalf("later group started with less than timeout + 2s left: calls=%d", calls)
	}
	if s.translator.local[work[0].key]["status"] != "translated" {
		t.Fatal("first group did not finish")
	}
	for _, item := range work[1:] {
		if s.translator.local[item.key]["status"] != "pending" {
			t.Fatal("later group not deferred")
		}
		if hit, _ := cache.Get(context.Background(), item.key, nil); hit {
			t.Fatal("deferred article booked without request")
		}
	}
	now = now.Add(2 * time.Minute)
	redis.FastForward(2 * time.Minute)
	next := newNewsTranslator(s)
	next.hydrate(work)
	if calls != 3 {
		t.Fatal("deferred groups did not resume", calls)
	}
	for _, item := range work {
		if next.local[item.key]["status"] != "translated" {
			t.Fatal(next.local[item.key])
		}
	}
}

func hydrateTranslationSlot(translator *newsTranslator, input []any) M {
	work := []translationItem{}
	for _, a := range normalizeArticles(input) {
		work = append(work, translationItem{translator.contentKey(a), a})
	}
	translator.hydrate(work)
	return translator.translate(input)
}

func TestTranslationPartialOmissionStaysPerArticle(t *testing.T) {
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		input := translationPayload(r)
		return translationReply(input[:1], false), nil
	})
	s.app.Env["DEEPSEEK_API_KEY"] = "test"
	input := isolationInput()[:2]
	_ = awaitSettledTranslation(t, s.translator, input)
	articles := normalizeArticles(input)
	var good, missing M
	_, _ = s.app.Cache.Get(context.Background(), s.translator.contentKey(articles[0]), &good)
	_, _ = s.app.Cache.Get(context.Background(), s.translator.contentKey(articles[1]), &missing)
	if good["status"] != "translated" || missing["reason"] != "ID_MISMATCH" || n(missing["failures"]) != 1 {
		t.Fatal(good, missing)
	}
	for _, a := range articles {
		if hit, _ := s.app.Cache.Get(context.Background(), s.translator.contentKey(a)+":isolate", nil); hit {
			t.Fatal("partial omission isolated batch")
		}
	}
}
