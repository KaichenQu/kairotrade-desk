package market

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"io"
	"kairotrade/internal/core"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newsInput() []any {
	return []any{M{"title": "Company revenue increases 5%", "description": "Profit grew 5% in 2026.", "url": "https://example.com/news/company?ref=source", "sources": []string{"Reuters"}, "published_at": "2026-10-17T10:00:00.000Z"}}
}
func modelTranslation(request *http.Request, bad bool) (*http.Response, error) {
	var body M
	b, _ := io.ReadAll(request.Body)
	json.Unmarshal(b, &body)
	messages := arr(body["messages"])
	var input M
	json.Unmarshal([]byte(str(obj(messages[1])["content"])), &input)
	values := []any{}
	for i, raw := range arr(input["articles"]) {
		a := obj(raw)
		title := "公司营收增长5%"
		if bad && i == 1 {
			title = "公司营收增长999%"
		}
		description := ""
		if str(a["description"]) != "" {
			description = "公司利润在2026年增长5%。"
		}
		values = append(values, M{"id": a["id"], "title": title, "description": description})
	}
	content, _ := json.Marshal(M{"articles": values})
	return jsonResponse(M{"choices": []any{M{"finish_reason": "stop", "message": M{"content": string(content)}}}}), nil
}
func awaitTranslation(t *testing.T, translator *newsTranslator, input []any) M {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		v := translator.translate(input)
		if v["translationStatus"] != "pending" {
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("translation did not settle")
	return nil
}
func TestTranslationPendingDedupAndProvenance(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != "https://api.deepseek.com/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("wrong configured endpoint or authorization")
		}
		var body M
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		json.Unmarshal(b, &body)
		if body["model"] != "deepseek-flash" || obj(body["thinking"])["type"] != "disabled" || obj(body["response_format"])["type"] != "json_object" {
			t.Error(body)
		}
		if strings.Contains(str(obj(arr(body["messages"])[1])["content"]), "example.com") {
			t.Error("unnecessary provenance sent to translation")
		}
		<-release
		return modelTranslation(r, false)
	})
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	translator := s.translator
	for i := 0; i < 4; i++ {
		if translator.translate(newsInput())["translationStatus"] != "pending" {
			t.Fatal("not pending")
		}
	}
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	v := awaitTranslation(t, translator, newsInput())
	if v["translationStatus"] != "translated" || calls.Load() != 1 {
		t.Fatal(v, calls.Load())
	}
	a := obj(arr(v["articles"])[0])
	if a["title"] != "公司营收增长5%" || a["original_title"] != "Company revenue increases 5%" || a["published_at"] != "2026-10-17T10:00:00.000Z" || a["url"] != obj(newsInput()[0])["url"] {
		t.Fatal(a)
	}
}
func TestTranslationExactUnitsAndCurrencyInvariant(t *testing.T) {
	good := [][2]string{{"$2 million a year", "每年收入200万美元"}, {"Reserve has 17 million barrels", "储备含1700万桶原油"}, {"Value reaches $1.25 billion", "估值达到12.5亿美元"}, {"Volume reaches 0.1 million", "交易量达到10万"}, {"Value reaches $2.5bn", "估值达到25亿美元"}, {"Volume reaches 100k", "交易量达到10万"}, {"Value reaches $1 trillion", "估值达到1万亿美元"}, {"Volume reaches 9007199254740993 million", "交易量达到900719925474099300万"}, {"Profit grows 5 percent", "利润增长5%"}, {"Profit grew -5%", "利润增长-5%"}}
	bad := [][2]string{{"Reserve has 17 million barrels", "储备含1800万桶原油"}, {"$2 million a year", "每年收入200万欧元"}, {"Profit grows 5 percent", "利润增长80%"}, {"Value reaches $1.25 billion", "估值达到12.6亿美元"}, {"Value reaches 5", "估值达到5%"}, {"Profit grew -5%", "利润增长5%"}}
	for _, cases := range []struct {
		list  [][2]string
		valid bool
	}{{good, true}, {bad, false}} {
		for _, c := range cases.list {
			a := normalizeArticles([]any{M{"title": c[0], "description": "", "url": "https://example.com/units"}})
			value := M{"articles": []any{M{"id": a[0]["id"], "title": c[1], "description": ""}}}
			e := validateTranslations(value, a)
			if (e == nil) != cases.valid {
				t.Fatalf("%s -> %s: %v source=%v translated=%v", c[0], c[1], e, quantities(c[0]), quantities(c[1]))
			}
		}
	}
}
func TestTranslationRejectsUnsafeMismatchedAndEnglishOutput(t *testing.T) {
	a := normalizeArticles(newsInput())
	id := a[0]["id"]
	for _, v := range []M{{"articles": []any{}}, {"articles": []any{M{"id": "fake", "title": "公司营收增长5%", "description": "公司利润在2026年增长5%。"}}}, {"articles": []any{M{"id": id, "title": "English financial markets update 中文", "description": "公司利润在2026年增长5%。"}}}, {"articles": []any{M{"id": id, "title": "<img>公司营收增长5%", "description": "公司利润在2026年增长5%。"}}}, {"articles": []any{M{"id": id, "title": "公司营收增长5%", "description": "详见 https://evil.example。"}}}, {"articles": []any{M{"id": id, "title": "公司营收增长5%", "description": "公司利润在2026年增长5%。", "url": "extra"}}}, {"articles": []any{}, "instructions": "extra"}} {
		if validateTranslations(v, a) == nil {
			t.Fatal(v)
		}
	}
	item := M{"id": id, "title": "公司营收增长5%", "description": "公司利润在2026年增长5%。"}
	if validateTranslations(M{"articles": []any{item, item}}, a) == nil {
		t.Fatal("duplicate accepted")
	}
}
func TestTranslationNormalizesBoundsAndNoKeyOrAlreadyChinese(t *testing.T) {
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) { t.Error("must not pay"); return nil, nil })
	v := s.translator.translate(newsInput())
	if v["translationStatus"] != "unavailable" || v["translationReason"] != "CONFIGURATION_REQUIRED" || obj(arr(v["articles"])[0])["title"] != "中文翻译暂不可用" {
		t.Fatal(v)
	}
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	v = s.translator.translate([]any{M{"title": "公司发布季度业绩", "description": "公司披露收入和利润。", "url": "https://example.com/chinese"}})
	if v["translationStatus"] != "translated" {
		t.Fatal(v)
	}
	for _, target := range []string{"javascript:alert(1)", "https://user:pass@example.com"} {
		if len(normalizeArticles([]any{M{"title": "x", "url": target}})) != 0 {
			t.Fatal(target)
		}
	}
	input := []any{}
	for i := 0; i < 20; i++ {
		input = append(input, M{"title": strings.Repeat("a", 500), "description": strings.Repeat("b", 2000), "url": "https://example.com/" + string(rune('a'+i))})
	}
	a := normalizeArticles(input)
	if len(a) != 12 || len(str(a[0]["title"])) != 240 || len(str(a[0]["description"])) != 800 {
		t.Fatal(len(a))
	}
}
func TestTranslationContentCacheAcrossPublishersAndModels(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return modelTranslation(r, false) })
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	if awaitTranslation(t, s.translator, newsInput())["translationStatus"] != "translated" {
		t.Fatal("first failed")
	}
	input := newsInput()
	obj(input[0])["url"] = "https://other-publisher.example/same"
	other := newNewsTranslator(s)
	v := awaitTranslation(t, other, input)
	if calls.Load() != 1 || v["translationStatus"] != "translated" || obj(arr(v["articles"])[0])["url"] != "https://other-publisher.example/same" {
		t.Fatal(v, calls.Load())
	}
	s.app.Env["DEEPSEEK_SIGNAL_MODEL"] = "future-test-model"
	if awaitTranslation(t, newNewsTranslator(s), input)["translationStatus"] != "translated" || calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	key := other.contentKey(normalizeArticles(input)[0])
	_ = key
}
func TestTranslationPartialValidationKeepsSuccessfulSiblings(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return modelTranslation(r, true) })
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	input := newsInput()
	input = append(input, M{"title": "Other company revenue increases 5%", "description": "Profit grew 5% in 2026.", "url": "https://example.com/other"}, M{"title": "Third company revenue increases 5%", "description": "Profit grew 5% in 2026.", "url": "https://example.com/third"})
	v := awaitTranslation(t, s.translator, input)
	if v["translationStatus"] != "unavailable" || v["translationReason"] != "UNSUPPORTED_NUMBER" {
		t.Fatal(v)
	}
	good := 0
	for _, a := range arr(v["articles"]) {
		if obj(a)["translation_status"] == "translated" {
			good++
		}
	}
	if good != 2 {
		t.Fatal(v)
	}
	v = awaitTranslation(t, newNewsTranslator(s), input)
	if calls.Load() != 1 || v["translationReason"] != "UNSUPPORTED_NUMBER" {
		t.Fatal(v, calls.Load())
	}
	// A number rejection repeats on every retry, so it stays cached far longer than other failures.
	long := 0
	for _, a := range normalizeArticles(input) {
		if r := s.translator.local[s.translator.contentKey(a)]; r["status"] == "unavailable" {
			exp, _ := number(r["expiresAt"])
			if time.UnixMilli(int64(exp)).Sub(s.now()) > 30*time.Minute {
				long++
			}
		}
	}
	if long != 1 {
		t.Fatal(long)
	}
}
func TestTranslationTimeoutAndPaidFailureLeaseSuppressRetries(t *testing.T) {
	var calls atomic.Int32
	var cancelled atomic.Bool
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		<-r.Context().Done()
		cancelled.Store(true)
		return nil, r.Context().Err()
	})
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	s.translator.timeout = 5 * time.Millisecond
	v := awaitTranslation(t, s.translator, newsInput())
	if v["translationReason"] != "TRANSLATION_TIMEOUT" || !cancelled.Load() {
		t.Fatal(v, cancelled.Load())
	}
	other := newNewsTranslator(s)
	v = awaitTranslation(t, other, newsInput())
	if calls.Load() != 1 || v["translationReason"] != "TRANSLATION_TIMEOUT" {
		t.Fatal(v, calls.Load())
	}
	_, acquired, e := s.app.Cache.Acquire(context.Background(), s.translator.lockKey(), time.Second)
	if e != nil || acquired {
		t.Fatal("failed paid lease released", acquired, e)
	}
}
func TestTranslationRefusesUncertainConfiguredRedis(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return modelTranslation(r, false) })
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	s.app.Cache = core.NewCache("invalid redis configuration")
	defer s.app.Cache.Close()
	v := awaitTranslation(t, s.translator, newsInput())
	if calls.Load() != 0 || v["translationReason"] != "CACHE_UNAVAILABLE" {
		t.Fatal(v, calls.Load())
	}
}
func TestNewsFeedSharedCacheAndChineseTranslation(t *testing.T) {
	var feed, paid atomic.Int32
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "finnhub.io" {
			feed.Add(1)
		} else {
			paid.Add(1)
		}
		return nil, errors.New("GET must not contact source")
	})
	s.app.Env["FINNHUB_API_KEY"], s.app.Env["DEEPSEEK_API_KEY"] = "finnhub-test-key", "deepseek-test-key"
	code, _ := request(t, mux, "/api/news")
	if code != 503 || feed.Load() != 0 || paid.Load() != 0 {
		t.Fatal(code, feed.Load(), paid.Load())
	}
	article := M{"title": "公司营收增长5%", "description": "利润增长5%", "original_title": "Company revenue increases 5%", "url": "https://example.com/news"}
	at := time.Now()
	s.app.Cache.Set(context.Background(), publicKey("news", "general"), M{"articles": []any{article}, "translationStatus": "translated", "fetchedAt": at.UnixMilli(), "slot": publicSlot(at)}, publicSnapshotTTL)
	code, value := request(t, mux, "/api/news")
	if code != 200 || value["translationStatus"] != "translated" || obj(arr(value["articles"])[0])["original_title"] != article["original_title"] || value["cached"] != true || feed.Load() != 0 || paid.Load() != 0 {
		t.Fatal(code, value, feed.Load(), paid.Load())
	}
}

func TestContentHashMatchesExistingNodeJSONForHTMLAndUnicode(t *testing.T) {
	cases := []struct {
		input    []any
		expected string
	}{
		{[]any{"zh", "deepseek-flash", "AT&T 中文 🐈 \u2028 \u2029", `Literal \u2028 and \u2029 & growth`}, "f6c9852f03d11bf94796ac5bdd6fa45680e6b41530bd83f828d77b856ccdcf59"},
		{[]any{"zh", "deepseek-flash", `English < > & " quote`, `Literal backslash \ and slash /`}, "810b5702a917ba27a594c5d8a5e2c0ddc6be606fb436e38c314597e71c263881"},
	}
	for _, c := range cases {
		if actual := hash(c.input); actual != c.expected {
			t.Fatalf("cache hash mismatch: %s != %s; encoded=%q", actual, c.expected, stringify(c.input))
		}
		var decoded []any
		if e := json.Unmarshal(stringify(c.input), &decoded); e != nil {
			t.Fatal(e)
		}
		for i, v := range decoded {
			if v != c.input[i] {
				t.Fatalf("literal escape changed: %q != %q", v, c.input[i])
			}
		}
	}
	s, _ := testService(t, func(*http.Request) (*http.Response, error) { t.Fatal("no upstream needed"); return nil, nil })
	article := M{"title": cases[0].input[2], "description": cases[0].input[3]}
	if actual := s.translator.contentKey(article); actual != "news-translations:v2:article:"+cases[0].expected {
		t.Fatal(actual)
	}
}

func TestOverlappingTranslationBatchesReuseSiblingCompletedByAnotherProcess(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	batches := make(chan []any, 2)
	one, _ := testService(t, func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		request.Body = io.NopCloser(strings.NewReader(string(body)))
		var payload M
		json.Unmarshal(body, &payload)
		var input M
		json.Unmarshal([]byte(str(obj(arr(payload["messages"])[1])["content"])), &input)
		batches <- arr(input["articles"])
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return modelTranslation(request, false)
	})
	firstCache := core.NewCache("redis://" + redis.Addr())
	secondCache := core.NewCache("redis://" + redis.Addr())
	defer firstCache.Close()
	defer secondCache.Close()
	one.app.Cache = firstCache
	one.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	two := New(&core.App{Root: one.app.Root, Client: one.app.Client, Env: one.app.Env, Cache: secondCache})
	makeArticle := func(name string) any {
		return M{"title": name + " revenue increases 5%", "description": "Profit grew 5% in 2026.", "url": "https://example.com/" + name}
	}
	a, b, c := makeArticle("Alpha"), makeArticle("Beta"), makeArticle("Gamma")
	if one.translator.translate([]any{a, b})["translationStatus"] != "pending" {
		t.Fatal("first request did not start")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first batch not started")
	}
	if two.translator.translate([]any{b, c})["translationStatus"] != "pending" {
		t.Fatal("overlapping request did not wait")
	}
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatal("concurrent paid requests", calls.Load())
	}
	close(release)
	if awaitTranslation(t, one.translator, []any{a, b})["translationStatus"] != "translated" {
		t.Fatal("first failed")
	}
	result := awaitTranslation(t, two.translator, []any{b, c})
	if result["translationStatus"] != "translated" || calls.Load() != 2 {
		t.Fatal(result, calls.Load())
	}
	first, second := <-batches, <-batches
	if len(first) != 2 || len(second) != 1 || obj(second[0])["title"] != "Gamma revenue increases 5%" {
		t.Fatal(first, second)
	}
}

// tickerTranslation answers like the model, with per-headline tickers; a nil entry leaves the field out (old shape).
func tickerTranslation(r *http.Request, tickers map[string]any) (*http.Response, error) {
	var body, input M
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &body)
	json.Unmarshal([]byte(str(obj(arr(body["messages"])[1])["content"])), &input)
	values := []any{}
	for _, raw := range arr(input["articles"]) {
		a := obj(raw)
		item := M{"id": a["id"], "title": "公司股价上涨5%", "description": ""}
		if v := tickers[str(a["title"])]; v != nil {
			item["tickers"] = v
		}
		values = append(values, item)
	}
	content, _ := json.Marshal(M{"articles": values})
	return jsonResponse(M{"choices": []any{M{"finish_reason": "stop", "message": M{"content": string(content)}}}}), nil
}

func TestScheduledNewsTagsOnlyDirectoryTickers(t *testing.T) {
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "finnhub.io" {
			return jsonResponse([]any{
				M{"headline": "Nvidia shares rise 5%", "url": "https://n.example/a", "datetime": 300, "related": "AAPL,MSFT,TSLA"},
				M{"headline": "Index fund rises 5%", "url": "https://n.example/b", "datetime": 200, "related": "SPY"},
				M{"headline": "Oil rises 5%", "url": "https://n.example/c", "datetime": 100},
			}), nil
		}
		return tickerTranslation(r, map[string]any{
			"Nvidia shares rise 5%": []any{"nvda", "FAKE", "BRK.B", "NVDA"},
			"Oil rises 5%":          []any{"XOM is up", 7},
		})
	})
	s.app.Env["FINNHUB_API_KEY"], s.app.Env["DEEPSEEK_API_KEY"] = "finnhub-test-key", "test-key"
	ctx := context.Background()
	directory := M{}
	for _, symbol := range []string{"NVDA", "AAPL", "BRK-B", "MSFT", "TSLA", "XOM"} {
		directory[symbol] = M{"cik": 1}
	}
	_ = s.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": directory}, officialStale)
	value, err := s.fetchScheduledNews(ctx, "general")
	if err != nil || value["translationStatus"] != "translated" {
		t.Fatal(err, value)
	}
	got := map[string]string{}
	for _, raw := range arr(value["articles"]) {
		a := obj(raw)
		got[str(a["original_title"])] = strings.Join(a["tickers"].([]string), ",")
	}
	// Invented FAKE dropped, nvda/NVDA deduped, BRK.B normalized, related merged after, capped at 4; the row the
	// model gave no tickers keeps its related index fund; a malformed list yields none.
	want := map[string]string{"Nvidia shares rise 5%": "NVDA,BRK-B,AAPL,MSFT", "Index fund rises 5%": "SPY", "Oil rises 5%": ""}
	for title, tickers := range want {
		if got[title] != tickers {
			t.Fatalf("%s: got %q, want %q", title, got[title], tickers)
		}
	}
	if obj(arr(value["articles"])[0])["ticker"] != "AAPL,MSFT,TSLA" {
		t.Fatal("old ticker field must stay", arr(value["articles"])[0])
	}
}

func TestCachedTranslationWithoutTickersStillServes(t *testing.T) {
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) { t.Error("must not pay"); return nil, nil })
	s.app.Env["DEEPSEEK_API_KEY"] = "test-key"
	ctx := context.Background()
	a := normalizeArticles(newsInput())[0]
	old := M{"version": 2, "status": "translated", "title": "公司营收增长5%", "description": "公司利润在2026年增长5%。", "expiresAt": s.now().Add(time.Hour).UnixMilli()}
	_ = s.app.Cache.Set(ctx, s.translator.contentKey(a), old, time.Hour)
	v := awaitTranslation(t, s.translator, newsInput())
	s.tagNewsTickers(ctx, arr(v["articles"]))
	article := obj(arr(v["articles"])[0])
	if v["translationStatus"] != "translated" || article["title"] != "公司营收增长5%" || len(article["tickers"].([]string)) != 0 {
		t.Fatal(v)
	}
	body, _ := json.Marshal(article)
	if !strings.Contains(string(body), `"tickers":[]`) {
		t.Fatal("tickers must serialize as an empty list", string(body))
	}
}

func TestTranslationTickersFieldIsOptionalButNotOpen(t *testing.T) {
	a := normalizeArticles(newsInput())
	id := a[0]["id"]
	reply := func(extra M) M {
		item := M{"id": id, "title": "公司营收增长5%", "description": "公司利润在2026年增长5%。"}
		for k, v := range extra {
			item[k] = v
		}
		return M{"articles": []any{item}}
	}
	for _, extra := range []M{nil, {"tickers": []any{}}, {"tickers": []any{"NVDA"}}, {"tickers": "NVDA"}} {
		if e := validateTranslations(reply(extra), a); e != nil {
			t.Fatal(extra, e)
		}
	}
	if validateTranslations(reply(M{"tickers": []any{}, "url": "extra"}), a) == nil {
		t.Fatal("a fifth field must still be rejected")
	}
	out, _ := collectTranslations(reply(M{"tickers": []any{"brk.b", "<b>", "A", "B", "C", "D"}}), a)
	if got := out.translations[str(id)]["tickers"].([]any); len(got) != 4 || got[0] != "BRK-B" || got[1] != "A" {
		t.Fatal(got)
	}
}

// toneTranslation answers like the model: per headline, tickers plus a tone and subject judgement.
func toneTranslation(r *http.Request, replies map[string]M, inputs map[string]any) (*http.Response, error) {
	var body, input M
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &body)
	json.Unmarshal([]byte(str(obj(arr(body["messages"])[1])["content"])), &input)
	values := []any{}
	for _, raw := range arr(input["articles"]) {
		a := obj(raw)
		inputs[str(a["title"])] = a["tickers"]
		item := M{"id": a["id"], "title": "公司股价上涨5%", "description": ""}
		for k, v := range replies[str(a["title"])] {
			item[k] = v
		}
		values = append(values, item)
	}
	content, _ := json.Marshal(M{"articles": values})
	return jsonResponse(M{"choices": []any{M{"finish_reason": "stop", "message": M{"content": string(content)}}}}), nil
}

func TestScheduledNewsCarriesToneOnlyForAValidSubject(t *testing.T) {
	var calls atomic.Int32
	inputs := map[string]any{}
	replies := map[string]M{
		"Nvidia shares rise 5%": {"tickers": []any{"NVDA"}, "tone": "bullish", "subject": "NVDA"},
		"Index fund falls 5%":   {"tickers": []any{}, "tone": "bearish", "subject": "market"},
		"Oil rises 5%":          {"tickers": []any{}, "tone": "neutral", "subject": "market"},
		"Apple rises 5%":        {"tickers": []any{"AAPL"}, "tone": "bullish", "subject": "TSLA"},
		"Microsoft rises 5%":    {"tickers": []any{"MSFT"}, "tone": "moon", "subject": "MSFT"},
		"Fake Corp rises 5%":    {"tickers": []any{"FAKE"}, "tone": "bullish", "subject": "FAKE"},
		"Berkshire rises 5%":    {"tickers": []any{}, "tone": "bearish", "subject": "brk.b"},
	}
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "finnhub.io" {
			return jsonResponse([]any{
				M{"headline": "Nvidia shares rise 5%", "url": "https://n.example/a", "datetime": 700},
				M{"headline": "Index fund falls 5%", "url": "https://n.example/b", "datetime": 600, "related": "SPY"},
				M{"headline": "Oil rises 5%", "url": "https://n.example/c", "datetime": 500},
				M{"headline": "Apple rises 5%", "url": "https://n.example/d", "datetime": 400},
				M{"headline": "Microsoft rises 5%", "url": "https://n.example/e", "datetime": 300},
				M{"headline": "Fake Corp rises 5%", "url": "https://n.example/f", "datetime": 200},
				M{"headline": "Berkshire rises 5%", "url": "https://n.example/g", "datetime": 100, "related": "BRK.B"},
			}), nil
		}
		calls.Add(1)
		return toneTranslation(r, replies, inputs)
	})
	s.app.Env["FINNHUB_API_KEY"], s.app.Env["DEEPSEEK_API_KEY"] = "finnhub-test-key", "test-key"
	ctx := context.Background()
	directory := M{}
	for _, symbol := range []string{"NVDA", "AAPL", "MSFT", "TSLA", "BRK-B"} {
		directory[symbol] = M{"cik": 1}
	}
	_ = s.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": directory}, officialStale)
	value, err := s.fetchScheduledNews(ctx, "general")
	if err != nil || value["translationStatus"] != "translated" {
		t.Fatal(err, value)
	}
	// The source's related symbols reach the model as candidates.
	if got, _ := json.Marshal(inputs["Index fund falls 5%"]); string(got) != `["SPY"]` {
		t.Fatal("candidates", string(got))
	}
	if got, _ := json.Marshal(inputs["Oil rises 5%"]); string(got) != `[]` {
		t.Fatal("candidates", string(got))
	}
	judged := func(v M) map[string]string {
		got := map[string]string{}
		for _, raw := range arr(v["articles"]) {
			a := obj(raw)
			if a["translation_status"] != "translated" || a["title"] != "公司股价上涨5%" {
				t.Fatal("translation must survive a dropped judgement", a)
			}
			got[str(a["original_title"])] = str(a["tone"]) + " " + str(a["subject"])
		}
		return got
	}
	// A subject outside the candidates, an unknown tone, or a ticker the directory drops loses only the judgement.
	want := map[string]string{
		"Nvidia shares rise 5%": "bullish NVDA",
		"Index fund falls 5%":   "bearish market",
		"Oil rises 5%":          "neutral market",
		"Apple rises 5%":        " ",
		"Microsoft rises 5%":    " ",
		"Fake Corp rises 5%":    " ",
		"Berkshire rises 5%":    "bearish BRK-B",
	}
	got := judged(value)
	for title, judgement := range want {
		if got[title] != judgement {
			t.Fatalf("%s: got %q, want %q", title, got[title], judgement)
		}
	}
	// The judgement is cached with the translation: a fresh process serves it without paying again.
	s.translator = newNewsTranslator(s)
	again, err := s.fetchScheduledNews(ctx, "general")
	if err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	if got := judged(again); got["Nvidia shares rise 5%"] != "bullish NVDA" || got["Index fund falls 5%"] != "bearish market" {
		t.Fatal(got)
	}
}

func TestTranslationJudgementIsOptional(t *testing.T) {
	a := normalizeArticles([]any{M{"title": "Company revenue increases 5%", "description": "", "url": "https://example.com/a", "ticker": "NVDA"}})
	id := str(a[0]["id"])
	reply := func(extra M) M {
		item := M{"id": id, "title": "公司营收增长5%", "description": ""}
		for k, v := range extra {
			item[k] = v
		}
		return M{"articles": []any{item}}
	}
	for _, c := range []struct {
		extra         M
		tone, subject any
	}{
		{M{"tone": "bullish", "subject": "NVDA"}, "bullish", "NVDA"},
		{M{"tickers": []any{"AAPL"}, "tone": "bearish", "subject": "AAPL"}, "bearish", "AAPL"},
		{M{"tone": "neutral", "subject": "market"}, "neutral", "market"},
		{nil, nil, nil},
		{M{"tone": "bullish"}, nil, nil},
		{M{"subject": "NVDA"}, nil, nil},
		{M{"tone": "Bullish", "subject": "NVDA"}, nil, nil},
		{M{"tone": "bullish", "subject": "AAPL"}, nil, nil},
		{M{"tone": "bullish", "subject": "Market"}, nil, nil},
		{M{"tone": 1, "subject": []any{"NVDA"}}, nil, nil},
	} {
		out, e := collectTranslations(reply(c.extra), a)
		got := out.translations[id]
		if e != nil || got == nil || got["title"] != "公司营收增长5%" || got["tone"] != c.tone || got["subject"] != c.subject {
			t.Fatal(c.extra, e, got, out.rejected)
		}
	}
	if validateTranslations(reply(M{"tone": "bullish", "subject": "NVDA", "reason": "beat"}), a) == nil {
		t.Fatal("an unknown field must still be rejected")
	}
}
