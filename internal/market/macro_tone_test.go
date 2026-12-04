package market

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// macroModel answers a tone request; content is the raw model message, status the HTTP status.
type macroModel func(series []M) (content string, status int)

func macroToneTransport(t *testing.T, calls *atomic.Int32, seen chan<- []M, release <-chan struct{}, answer macroModel) roundTripper {
	return func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.bls.gov" {
			return jsonResponse(macroFixture()), nil
		}
		if r.URL.String() != "https://api.deepseek.com/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("unexpected model request", r.URL)
		}
		calls.Add(1)
		var body M
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		if obj(body["thinking"])["type"] != "disabled" {
			t.Error("macro tone request left thinking on", body["thinking"])
		}
		var input struct {
			Series []M `json:"series"`
		}
		_ = json.Unmarshal([]byte(str(obj(arr(body["messages"])[1])["content"])), &input)
		if seen != nil {
			seen <- input.Series
		}
		if release != nil {
			<-release
		}
		content, status := answer(input.Series)
		if status != 200 {
			return htmlResponse("upstream failure", status), nil
		}
		return jsonResponse(M{"choices": []any{M{"finish_reason": "stop", "message": M{"content": content}}}, "usage": M{"prompt_tokens": 10, "completion_tokens": 10}}), nil
	}
}

func toneAll(series []M) (string, int) {
	tones := []any{}
	for _, item := range series {
		tone := map[string]string{"cpi-yoy": "bearish", "payrolls": "bullish"}[str(item["id"])]
		if tone == "" {
			tone = "neutral"
		}
		tones = append(tones, M{"id": item["id"], "period": item["period"], "tone": tone})
	}
	b, _ := json.Marshal(M{"tones": tones})
	return string(b), 200
}

func macroToneService(t *testing.T, redis *miniredis.Miniredis, transport roundTripper) *Service {
	t.Helper()
	s := officialFixture(t, redis, transport)
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	return s
}

func awaitMacroToneIdle(t *testing.T, s *Service) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for s.macroToneBusy.Load() {
		if time.Now().After(deadline) {
			t.Fatal("macro tone judgement did not settle")
		}
		time.Sleep(time.Millisecond)
	}
}

func macroTones(t *testing.T, s *Service) map[string]any {
	t.Helper()
	status, v := callOfficial(t, s.Macro, "/api/macro")
	if status != 200 {
		t.Fatal(status, v)
	}
	out := map[string]any{}
	for _, raw := range arr(v["items"]) {
		if tone, ok := obj(raw)["tone"]; ok {
			out[str(obj(raw)["id"])] = tone
		}
	}
	return out
}

func TestMacroToneUsesCanonicalInputAndSharesCacheAcrossLanguages(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	seen := make(chan []M, 1)
	s := macroToneService(t, redis, macroToneTransport(t, &calls, seen, nil, toneAll))
	ctx := context.Background()
	s.syncPublicItem(ctx, publicSlot(s.now()), providerFor(t, s, kindMacro), "us")
	if err := s.store().SetShared(ctx, "official:macro-tone:v1:payrolls:2026-09", M{"tone": "bearish"}, macroToneRetention); err != nil {
		t.Fatal(err)
	}

	payroll := func(lang string) M {
		t.Helper()
		status, body := callOfficial(t, s.Macro, "/api/macro?lang="+lang)
		if status != 200 {
			t.Fatal(status, body)
		}
		for _, raw := range arr(body["items"]) {
			if item := obj(raw); item["id"] == "payrolls" {
				return item
			}
		}
		t.Fatal("missing payrolls", body)
		return nil
	}
	if item := payroll("en"); item["unit"] != "10,000 jobs" || item["label"] != "Nonfarm payrolls change" || item["tone"] != nil {
		t.Errorf("English payload has wrong display copy or a legacy tone: %v", item)
	}
	awaitMacroToneIdle(t, s)
	select {
	case series := <-seen:
		var item M
		for _, entry := range series {
			if entry["id"] == "payrolls" {
				item = entry
			}
		}
		if item["unit"] != "万人" || item["name"] != "非农新增" {
			t.Errorf("model did not receive the canonical payrolls definition: %v", series)
		}
	default:
		t.Fatal("no macro judgement was requested")
	}
	if item := payroll("zh"); item["unit"] != "万人" || item["label"] != "非农新增" || item["tone"] != "bullish" {
		t.Errorf("Chinese payload did not reuse the judgement: %v", item)
	}
	if item := payroll("en"); item["tone"] != "bullish" {
		t.Errorf("English payload did not reuse the judgement: %v", item)
	}
	awaitMacroToneIdle(t, s)
	if calls.Load() != 1 {
		t.Fatal("model calls", calls.Load())
	}
}

func TestMacroToneOneCallPerReleaseAcrossInstances(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	seen := make(chan []M, 4)
	release := make(chan struct{})
	transport := macroToneTransport(t, &calls, seen, release, toneAll)
	a, b := macroToneService(t, redis, transport), macroToneService(t, redis, transport)
	a.syncPublicItem(context.Background(), publicSlot(a.now()), providerFor(t, a, kindMacro), "us")

	// Numbers are served at once; the judgement runs behind the response.
	for i := 0; i < 3; i++ {
		if tones := macroTones(t, a); len(tones) != 0 {
			t.Fatal("tone before the model answered", tones)
		}
	}
	series := <-seen
	// The other instance is held off by the shared lease while the first call is in flight.
	if tones := macroTones(t, b); len(tones) != 0 {
		t.Fatal(tones)
	}
	awaitMacroToneIdle(t, b)
	close(release)
	awaitMacroToneIdle(t, a)

	byID := map[string]M{}
	for _, item := range series {
		byID[str(item["id"])] = item
	}
	if len(series) != 6 || byID["payrolls"]["value"] != 15.0 || byID["payrolls"]["previousValue"] != -10.0 || byID["payrolls"]["previousPeriod"] != "2026-08" || byID["payrolls"]["period"] != "2026-09" {
		t.Fatal("model input lacks current and previous release", series)
	}
	if _, ok := byID["cpi-yoy"]["previousValue"]; ok {
		t.Fatal("a missing previous release was invented", byID["cpi-yoy"])
	}
	want := map[string]any{"cpi-yoy": "bearish", "payrolls": "bullish", "unemployment": "neutral", "core-cpi-yoy": "neutral", "wages-yoy": "neutral", "ppi-yoy": "neutral"}
	for _, s := range []*Service{a, b} {
		got := macroTones(t, s)
		awaitMacroToneIdle(t, s)
		if len(got) != len(want) {
			t.Fatal(got)
		}
		for id, tone := range want {
			if got[id] != tone {
				t.Fatal(id, got)
			}
		}
	}
	// A restarted instance reads the shared cache: the same release is never judged twice.
	c := macroToneService(t, redis, transport)
	if got := macroTones(t, c); got["payrolls"] != "bullish" {
		t.Fatal(got)
	}
	awaitMacroToneIdle(t, c)
	if calls.Load() != 1 {
		t.Fatal("model calls", calls.Load())
	}
}

func TestMacroToneFailureOrInvalidReplyLeavesNoTone(t *testing.T) {
	for name, answer := range map[string]macroModel{
		"provider error": func([]M) (string, int) { return "", 500 },
		"malformed json": func([]M) (string, int) { return `{"tones":[`, 200 },
		"wrong shape":    func([]M) (string, int) { return `{"tones":"bullish"}`, 200 },
		"invalid items": func([]M) (string, int) {
			return `{"tones":[{"id":"cpi-yoy","period":"2026-09","tone":"very bullish"},{"id":"payrolls","period":"2026-08","tone":"bullish"},{"id":"unemployment","period":"2026-09","tone":"bearish","reason":"x"},{"id":"ppi-yoy","period":"2026-09","tone":"bullish"},{"id":"ppi-yoy","period":"2026-09","tone":"bearish"},{"id":"spx","period":"2026-09","tone":"bullish"}]}`, 200
		},
	} {
		t.Run(name, func(t *testing.T) {
			redis := miniredis.RunT(t)
			var calls atomic.Int32
			s := macroToneService(t, redis, macroToneTransport(t, &calls, nil, nil, answer))
			s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindMacro), "us")
			macroTones(t, s)
			awaitMacroToneIdle(t, s)
			if got := macroTones(t, s); len(got) != 0 {
				t.Fatal("tone without a valid judgement", got)
			}
			awaitMacroToneIdle(t, s)
			if calls.Load() != 1 {
				t.Fatal("failed judgement retried inside the lease", calls.Load())
			}
		})
	}
}

func TestMacroToneKeepsValidItemsAndDropsTheRest(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	answer := func([]M) (string, int) {
		return `{"tones":[{"id":"wages-yoy","period":"2026-09","tone":"bullish"},{"id":"cpi-yoy","period":"2026-09","tone":"up"}]}`, 200
	}
	seen := make(chan []M, 4)
	s := macroToneService(t, redis, macroToneTransport(t, &calls, seen, nil, answer))
	s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindMacro), "us")
	macroTones(t, s)
	awaitMacroToneIdle(t, s)
	got := macroTones(t, s)
	awaitMacroToneIdle(t, s)
	if len(got) != 1 || got["wages-yoy"] != "bullish" || calls.Load() != 1 {
		t.Fatal(got, calls.Load())
	}
	<-seen
	valid, invalid := physicalCacheKey(macroToneKey("wages-yoy", "2026-09")), physicalCacheKey(macroToneKey("cpi-yoy", "2026-09"))
	if redis.TTL(valid) != macroToneRetention || redis.TTL(invalid) != macroToneInvalidRetry {
		t.Fatal("retention", redis.TTL(valid), redis.TTL(invalid))
	}
	redis.FastForward(macroToneInvalidRetry + macroToneRetry)
	s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindMacro), "us")
	macroTones(t, s)
	awaitMacroToneIdle(t, s)
	retry := <-seen
	asked := map[string]bool{}
	for _, item := range retry {
		asked[str(item["id"])] = true
	}
	if len(retry) != 5 || !asked["cpi-yoy"] || asked["wages-yoy"] || calls.Load() != 2 {
		t.Fatal("expired markers should re-ask every release but the validated one", retry, calls.Load())
	}
}

func TestMacroToneNeedsAKey(t *testing.T) {
	var calls atomic.Int32
	s := officialFixture(t, miniredis.RunT(t), macroToneTransport(t, &calls, nil, nil, toneAll))
	s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindMacro), "us")
	if got := macroTones(t, s); len(got) != 0 || s.macroToneBusy.Load() || calls.Load() != 0 {
		t.Fatal(got, calls.Load())
	}
}
