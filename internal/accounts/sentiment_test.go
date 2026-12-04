package accounts

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"kairotrade/internal/core"
)

const sentimentToken = "fixture-sentiment-token"

func sentimentBody(link string, posts int) string {
	post := fmt.Sprintf(`{"url":%q,"author":"desk","text":"Long into inventories","at":"2026-10-28T07:30:00Z"}`, link)
	list := strings.TrimSuffix(strings.Repeat(post+",", posts), ",")
	return fmt.Sprintf(`{"generatedAt":"2026-10-28T08:00:00Z","items":[{"symbol":"CL","posts":[%s]},{"symbol":"ES","posts":[]}]}`, list)
}

func modelReply(items string) *http.Response {
	return response(200, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"items":` + items + `}`}}}, "usage": map[string]any{"prompt_tokens": 900, "completion_tokens": 120}})
}

// The machine routes are public, so they run through the real handler chain with no user in context.
// model answers the one chat completion an ingest makes; it receives the decoded request body.
var lookups int // admin users lookups made by the current fixture
var sentimentSvc *Service

// idle waits until the background analysis of the current fixture has finished.
func idle(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		sentimentSvc.mu.Lock()
		running := sentimentSvc.analysing
		sentimentSvc.mu.Unlock()
		if !running {
			return
		}
	}
	t.Fatal("analysis still running")
}

func sentimentFixture(t *testing.T, env map[string]string, model func(map[string]any) *http.Response) (func(method, path, token, body string) *httptest.ResponseRecorder, *http.ServeMux) {
	lookups = 0
	s, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/chat/completions" && model != nil:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			return model(body), nil
		case r.URL.Path == "/auth/v1/admin/users":
			lookups++
			return response(200, map[string]any{"users": []any{map[string]any{"id": "owner", "email": "owner@example.com"}}}), nil
		case r.URL.Path == "/rest/v1/watchlist" && q.Get("select") == "symbol" && q.Get("user_id") == "eq.owner":
			return response(200, []any{map[string]any{"symbol": "CL1!"}, map[string]any{"symbol": "ES1!"}, map[string]any{"symbol": "CL1!"}}), nil
		}
		t.Fatal("unexpected upstream", r.URL)
		return nil, nil
	})
	s.app.Cache = core.NewCache("")
	sentimentSvc = s
	h := core.Handler(s.app, mux)
	machine := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	return machine, mux
}

func sentimentEnv() map[string]string {
	env := sbEnv()
	env["OWNER_USER_ID"], env["SENTIMENT_INGEST_TOKEN"], env["DEEPSEEK_API_KEY"] = "owner", sentimentToken, "test-model-key"
	return env
}

func TestSentimentMachineRoutesRequireToken(t *testing.T) {
	unset, _ := sentimentFixture(t, sbEnv(), nil)
	for _, token := range []string{"", sentimentToken} {
		if w := unset("GET", "/api/sentiment/targets", token, ""); w.Code != 503 {
			t.Fatal("unset targets", w.Code)
		}
		if w := unset("POST", "/api/sentiment/ingest", token, sentimentBody("https://example.com/p", 1)); w.Code != 503 {
			t.Fatal("unset ingest", w.Code)
		}
	}
	machine, _ := sentimentFixture(t, sentimentEnv(), nil)
	for _, token := range []string{"", "wrong"} {
		if w := machine("GET", "/api/sentiment/targets", token, ""); w.Code != 401 {
			t.Fatal("targets", token, w.Code)
		}
		if w := machine("POST", "/api/sentiment/ingest", token, sentimentBody("https://example.com/p", 1)); w.Code != 401 {
			t.Fatal("ingest", token, w.Code)
		}
	}
	w := machine("GET", "/api/sentiment/targets", sentimentToken, "")
	if w.Code != 200 || w.Body.String() != `{"symbols":["CL1!","ES1!"]}`+"\n" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestSentimentIngestAnalysesPostsAndEveryoneReads(t *testing.T) {
	env := sentimentEnv()
	env["SENTIMENT_MODEL"] = "fixture-sentiment-model"
	calls, reply := 0, `[{"symbol":"CL","bias":"bullish","points":[{"tone":"bullish","text":"库存下降，多头盯 82 美元"},{"tone":"bearish","text":"OPEC 增产压制反弹"}],"posts":[{"i":0,"tone":"bullish","gist":"库存下降，看多"}],"themes":["库存"]},{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`
	machine, mux := sentimentFixture(t, env, func(body map[string]any) *http.Response {
		calls++
		messages := core.Array(body["messages"])
		user := core.String(core.Object(messages[len(messages)-1])["content"])
		if body["model"] != "fixture-sentiment-model" || core.Object(body["response_format"])["type"] != "json_object" || !strings.Contains(user, "Long into inventories") || strings.Contains(user, "example.com") {
			t.Fatal("model request", body)
		}
		return modelReply(reply)
	})
	if w := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", ""); w.Code != 200 || w.Body.String() != `{"items":[]}`+"\n" {
		t.Fatal("empty", w.Code, w.Body.String())
	}
	for name, body := range map[string]string{
		"gist on ingest":     strings.Replace(sentimentBody("https://example.com/p", 1), `"text":`, `"gist":"多","text":`, 1),
		"offTopic on ingest": strings.Replace(sentimentBody("https://example.com/p", 1), `"text":`, `"offTopic":true,"text":`, 1),
		"tone on ingest":     strings.Replace(sentimentBody("https://example.com/p", 1), `"text":`, `"tone":"bullish","text":`, 1),
		"bias on ingest":     strings.Replace(sentimentBody("https://example.com/p", 1), `"symbol":"CL",`, `"symbol":"CL","bias":"bullish",`, 1),
		"eleven posts":       sentimentBody("https://example.com/p", 11),
		"http url":           sentimentBody("http://example.com/p", 1),
		"userinfo url":       sentimentBody("https://user@example.com/p", 1),
	} {
		if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body); w.Code != 400 {
			t.Fatal(name, w.Code, w.Body.String())
		}
	}
	if calls != 0 {
		t.Fatal("rejected ingest reached the model", calls)
	}
	comma := strings.NewReplacer("08:00:00Z", "08:00:00,123Z", "07:30:00Z", "07:30:00,5Z").Replace(sentimentBody("https://example.com/p", 10))
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, comma); w.Code != 202 || w.Body.Len() != 0 {
		t.Fatal("ingest", w.Code, w.Body.String())
	}
	idle(t)
	key := sentimentItemKey("CL")
	if hit, err := sentimentSvc.app.Cache.Get(t.Context(), key, nil); err != nil || !hit {
		t.Fatal("shared symbol missing", hit, err)
	}
	if hit, _ := sentimentSvc.app.Cache.Get(t.Context(), legacySentimentKey, nil); hit {
		t.Fatal("ingest wrote legacy key")
	}
	if calls != 1 {
		t.Fatal("model calls", calls)
	}
	stored := func() string { return invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.String() }
	first := stored()
	var digest sentimentDigest
	if json.Unmarshal([]byte(first), &digest) != nil || digest.GeneratedAt != "2026-10-28T08:00:00Z" || len(digest.Items) != 2 {
		t.Fatal(first)
	}
	cl := digest.Items[0]
	if cl.Bias != "bullish" || cl.Summary != "" || len(cl.Points) != 2 || cl.Points[0] != (sentimentPoint{"bullish", "库存下降，多头盯 82 美元", ""}) || cl.Points[1].Tone != "bearish" || len(cl.Posts) != 10 || cl.Posts[0].At != "2026-10-28T07:30:00Z" || cl.Posts[0].URL != "https://example.com/p" || digest.Items[1].Bias != "neutral" {
		t.Fatal(first)
	}
	if cl.Posts[0].Gist != "库存下降，看多" || cl.Posts[0].Tone != "bullish" || cl.Posts[1].Gist != "" || cl.Posts[1].Tone != "" || strings.Contains(first, `"summary"`) || strings.Count(first, `"gist"`) != 1 {
		t.Fatal("gist", first)
	}
	for name, bad := range map[string]string{
		"invalid bias": `[{"symbol":"CL","bias":"up","points":[{"tone":"bullish","text":"x"}],"themes":[]},{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`,
		"missing item": `[{"symbol":"CL","bias":"bullish","points":[{"tone":"bullish","text":"x"}],"themes":[]}]`,
		"long theme":   `[{"symbol":"CL","bias":"bullish","points":[{"tone":"bullish","text":"x"}],"themes":["` + strings.Repeat("长", 25) + `"]},{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`,
		"wrong symbol": `[{"symbol":"ES","bias":"bullish","points":[{"tone":"bullish","text":"x"}],"themes":[]},{"symbol":"CL","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`,
	} {
		reply = bad
		if w := machine("POST", "/api/sentiment/ingest", sentimentToken, sentimentBody("https://example.com/q", 1)); w.Code != 202 {
			t.Fatal(name, w.Code, w.Body.String())
		}
		idle(t)
		if got := stored(); got != first {
			t.Fatal(name, "replaced the previous digest", got)
		}
	}
	failing, failingMux := sentimentFixture(t, env, func(map[string]any) *http.Response { return response(500, map[string]any{}) })
	if w := failing("POST", "/api/sentiment/ingest", sentimentToken, sentimentBody("https://example.com/p", 1)); w.Code != 202 {
		t.Fatal("model failure", w.Code, w.Body.String())
	}
	idle(t)
	if w := invoke(failingMux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", ""); w.Body.String() != `{"items":[]}`+"\n" {
		t.Fatal("failure stored a digest", w.Body.String())
	}
	for _, user := range []string{"alice", ""} {
		if w := invoke(mux, "GET", "/api/sentiment?symbols=CL,ES", nil, "", user, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "bullish") {
			t.Fatal(user, w.Code, w.Body.String())
		}
	}
	_, unowned := sentimentFixture(t, sbEnv(), nil)
	if w := invoke(unowned, "GET", "/api/sentiment?lang=zh", nil, "", "owner", ""); w.Code != 200 {
		t.Fatal("unset owner", w.Code)
	}
}

func TestSentimentIngestRunsOneAnalysisAtATime(t *testing.T) {
	release, started := make(chan struct{}), make(chan struct{}, 2)
	machine, mux := sentimentFixture(t, sentimentEnv(), func(map[string]any) *http.Response {
		started <- struct{}{}
		<-release
		return modelReply(`[{"symbol":"CL","bias":"bullish","points":[{"tone":"bullish","text":"库存下降"}],"themes":[]},{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`)
	})
	body := sentimentBody("https://example.com/p", 1)
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body); w.Code != 202 {
		t.Fatal("first", w.Code, w.Body.String())
	}
	<-started
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body); w.Code != 409 || !strings.Contains(w.Body.String(), "ANALYSIS_RUNNING") {
		t.Fatal("second", w.Code, w.Body.String())
	}
	close(release)
	idle(t)
	if got := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.String(); !strings.Contains(got, "库存下降") {
		t.Fatal("not stored", got)
	}
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body); w.Code != 202 {
		t.Fatal("after finish", w.Code, w.Body.String())
	}
	idle(t)
}

func TestSentimentOwnerFromEmailOnly(t *testing.T) {
	env := sentimentEnv()
	delete(env, "OWNER_USER_ID")
	env["OWNER_EMAIL"] = "owner@example.com"
	machine, mux := sentimentFixture(t, env, nil)
	for range 2 {
		if w := machine("GET", "/api/sentiment/targets", sentimentToken, ""); w.Code != 200 || w.Body.String() != `{"symbols":["CL1!","ES1!"]}`+"\n" {
			t.Fatal("targets", w.Code, w.Body.String())
		}
	}
	if lookups != 1 {
		t.Fatal("owner id should be cached after one lookup, got", lookups)
	}
	as := func(id, email string) int {
		r := httptest.NewRequest("GET", "/api/sentiment", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: id, Email: email})))
		return w.Code
	}
	if c := as("any-id", "OWNER@example.com"); c != 200 {
		t.Fatal("owner by email", c)
	}
	if c := as("any-id", "other@example.com"); c != 200 {
		t.Fatal("other email", c)
	}
	if c := as("any-id", ""); c != 200 {
		t.Fatal("no email", c)
	}
}

func TestSentimentTargetsWithoutOwnerConfigIs503(t *testing.T) {
	env := sentimentEnv()
	delete(env, "OWNER_USER_ID")
	machine, _ := sentimentFixture(t, env, nil)
	if w := machine("GET", "/api/sentiment/targets", sentimentToken, ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
}

func TestSentimentIngestKeepsTranslationAndEngagement(t *testing.T) {
	var prompt string
	machine, mux := sentimentFixture(t, sentimentEnv(), func(body map[string]any) *http.Response {
		messages := core.Array(body["messages"])
		prompt = core.String(core.Object(messages[len(messages)-1])["content"])
		return modelReply(`[{"symbol":"CL","bias":"bullish","points":[{"tone":"bullish","text":"库存下降"}],"themes":[]},{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`)
	})
	// The first post carries the new fields; the second stays in the old format.
	body := func(extra string) string {
		post := `{"url":"https://example.com/p","author":"desk","text":"Long into inventories","at":"2026-10-28T07:30:00Z"`
		return `{"generatedAt":"2026-10-28T08:00:00Z","items":[{"symbol":"CL","posts":[` + post + extra + `},` + post + `}]},{"symbol":"ES","posts":[]}]}`
	}
	for name, extra := range map[string]string{
		"negative likes":   `,"likes":-1`,
		"negative reposts": `,"reposts":-5`,
		"negative views":   `,"views":-100`,
		"long zh":          `,"zh":"` + strings.Repeat("译", 401) + `"`,
		"fractional views": `,"views":1.5`,
		"string likes":     `,"likes":"12"`,
	} {
		if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body(extra)); w.Code != 400 {
			t.Fatal(name, w.Code, w.Body.String())
		}
	}
	zh := strings.Repeat("译", 399) + "完"
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body(`,"zh":"`+zh+`","likes":0,"reposts":12,"views":3400000`)); w.Code != 202 {
		t.Fatal("ingest", w.Code, w.Body.String())
	}
	idle(t)
	if strings.Contains(prompt, "译") || strings.Contains(prompt, "3400000") || !strings.Contains(prompt, "Long into inventories") {
		t.Fatal("prompt carries more than author, text and at", prompt)
	}
	got := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.String()
	var digest sentimentDigest
	if json.Unmarshal([]byte(got), &digest) != nil || len(digest.Items) != 2 || len(digest.Items[0].Posts) != 2 {
		t.Fatal(got)
	}
	first, second := digest.Items[0].Posts[0], digest.Items[0].Posts[1]
	if first.Zh != zh || first.Likes == nil || *first.Likes != 0 || *first.Reposts != 12 || *first.Views != 3400000 {
		t.Fatal("new fields lost", got)
	}
	if second.Zh != "" || second.Likes != nil || second.Reposts != nil || second.Views != nil || strings.Count(got, `"likes"`) != 1 {
		t.Fatal("absent fields should stay absent", got)
	}
}

// analysed runs one ingest of body against a model that answers reply, and returns the stored digest.
func analysed(t *testing.T, body, reply string) sentimentDigest {
	t.Helper()
	machine, mux := sentimentFixture(t, sentimentEnv(), func(map[string]any) *http.Response { return modelReply(reply) })
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, body); w.Code != 202 {
		t.Fatal("ingest", w.Code, w.Body.String())
	}
	idle(t)
	got := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.String()
	var digest sentimentDigest
	if json.Unmarshal([]byte(got), &digest) != nil {
		t.Fatal(got)
	}
	return digest
}

func TestSentimentMarksOffTopicPostsOnlyOnExplicitFalse(t *testing.T) {
	digest := analysed(t, sentimentBody("https://example.com/p", 5), `[{"symbol":"CL","bias":"neutral","points":[{"tone":"neutral","text":"观望"}],"themes":[],
		"posts":[{"i":0,"tone":"neutral","gist":"一","onTopic":false},{"i":1,"tone":"neutral","gist":"二","onTopic":true},{"i":2,"tone":"neutral","gist":"三"},{"i":3,"tone":"neutral","gist":"四","onTopic":"false"},{"i":4,"tone":"neutral","gist":"五","onTopic":0}]},
		{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[]}]`)
	got := []bool{}
	for _, post := range digest.Items[0].Posts {
		got = append(got, post.OffTopic)
	}
	if fmt.Sprint(got) != "[true false false false false]" {
		t.Fatal("offTopic", got)
	}
	raw, _ := json.Marshal(digest.Items[0].Posts)
	if strings.Count(string(raw), `"offTopic"`) != 1 {
		t.Fatal("offTopic is omitted unless true", string(raw))
	}
}

func TestSentimentDropsInvalidPointsAndGistsOnly(t *testing.T) {
	long := strings.Repeat("长", 43)
	digest := analysed(t, sentimentBody("https://example.com/p", 4), `[{"symbol":"CL","bias":"mixed","themes":["库存"],
		"points":[{"tone":"bullish","text":"库存连降三周"},{"tone":"bearish","text":"`+long+`"},{"tone":"up","text":"未知语气"},{"tone":"neutral","text":"  "},"bare",{"tone":"bearish","text":"跌破 80 美元转空"},{"tone":"neutral","text":"周四 OPEC 开会"},{"tone":"neutral","text":"第四条"},{"tone":"neutral","text":"第五条多余"}],
		"posts":[{"i":3,"tone":"bearish","gist":"跌破 80 转空"},{"i":4,"tone":"bullish","gist":"越界"},{"i":-1,"tone":"bullish","gist":"负序号"},{"tone":"neutral","gist":"缺序号"},{"i":1,"tone":"sideways","gist":"未知语气"},{"i":2,"tone":"bullish","gist":"`+strings.Repeat("长", 61)+`"},{"i":"0","tone":"bullish","gist":"字符串序号"},{"i":0,"tone":"bullish","gist":"库存下降看多"},{"i":0,"tone":"bearish","gist":"重复序号"}]},
		{"symbol":"ES","bias":"neutral","points":[{"tone":"neutral","text":"讨论很少"}],"themes":[],"posts":[]}]`)
	if len(digest.Items) != 2 {
		t.Fatal(digest)
	}
	cl := digest.Items[0]
	want := []sentimentPoint{{Tone: "bullish", Text: "库存连降三周"}, {Tone: "bearish", Text: "跌破 80 美元转空"}, {Tone: "neutral", Text: "周四 OPEC 开会"}, {Tone: "neutral", Text: "第四条"}}
	if cl.Bias != "mixed" || fmt.Sprint(cl.Points) != fmt.Sprint(want) {
		t.Fatal("points", cl.Points)
	}
	gists := []string{}
	for _, post := range cl.Posts {
		gists = append(gists, post.Tone+":"+post.Gist)
	}
	if fmt.Sprint(gists) != "[bullish:库存下降看多 : : bearish:跌破 80 转空]" {
		t.Fatal("gists", gists)
	}
	digest = analysed(t, sentimentBody("https://example.com/p", 1), `[{"symbol":"CL","bias":"bullish","points":[{"tone":"up","text":"x"}],"themes":[]},{"symbol":"ES","bias":"neutral","themes":[]}]`)
	if len(digest.Items) != 2 || digest.Items[0].Points != nil || digest.Items[0].Posts[0].Gist != "" || digest.Items[1].Points != nil {
		t.Fatal("an item whose points all fail keeps the item without points", digest)
	}
}

// echo answers every symbol in the prompt with one neutral point and a gist for post 0, and records the chunk size.
func echo(t *testing.T, sizes *[]int, mu *sync.Mutex) func(map[string]any) *http.Response {
	return func(body map[string]any) *http.Response {
		messages := core.Array(body["messages"])
		var prompt struct {
			Items []struct {
				Symbol string `json:"symbol"`
				Posts  []struct {
					I *int `json:"i"`
				} `json:"posts"`
			} `json:"items"`
		}
		json.Unmarshal([]byte(core.String(core.Object(messages[len(messages)-1])["content"])), &prompt)
		mu.Lock()
		*sizes = append(*sizes, len(prompt.Items))
		mu.Unlock()
		reply := []string{}
		for _, item := range prompt.Items {
			if item.Symbol == "BAD" {
				return modelReply(`[]`)
			}
			if len(item.Posts) != 1 || item.Posts[0].I == nil || *item.Posts[0].I != 0 {
				t.Error("post index missing from the prompt", item)
			}
			reply = append(reply, fmt.Sprintf(`{"symbol":%q,"bias":"neutral","points":[{"tone":"neutral","text":"%s 观望"}],"themes":[],"posts":[{"i":0,"tone":"neutral","gist":"%s 横盘"}]}`, item.Symbol, item.Symbol, item.Symbol))
		}
		return modelReply("[" + strings.Join(reply, ",") + "]")
	}
}

func batchOf(symbols ...string) string {
	items := []string{}
	for i, symbol := range symbols {
		items = append(items, fmt.Sprintf(`{"symbol":%q,"posts":[{"url":"https://example.com/%d","author":"desk","text":"flat"}]}`, symbol, i))
	}
	return `{"generatedAt":"2026-10-28T08:00:00Z","items":[` + strings.Join(items, ",") + `]}`
}

func TestSentimentChunksSymbolsAndKeepsOrder(t *testing.T) {
	var mu sync.Mutex
	sizes := []int{}
	machine, mux := sentimentFixture(t, sentimentEnv(), echo(t, &sizes, &mu))
	symbols := []string{}
	for i := range 14 {
		symbols = append(symbols, fmt.Sprintf("S%d", i))
	}
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, batchOf(symbols...)); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	idle(t)
	slices.Sort(sizes)
	if !slices.Equal(sizes, []int{2, 2, 2, 2, 2, 2, 2}) {
		t.Fatal("chunk sizes", sizes)
	}
	var digest sentimentDigest
	json.Unmarshal(invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.Bytes(), &digest)
	if len(digest.Items) != 14 {
		t.Fatal(digest)
	}
	for i, item := range digest.Items {
		if item.Symbol != symbols[i] || item.Points[0].Text != symbols[i]+" 观望" || item.Posts[0].Gist != symbols[i]+" 横盘" {
			t.Fatal(i, item)
		}
	}
}

func TestSentimentSplitsSixSymbolsAndKeepsTheGoodChunks(t *testing.T) {
	var mu sync.Mutex
	sizes, limits := []int{}, []string{}
	inner := echo(t, &sizes, &mu)
	machine, mux := sentimentFixture(t, sentimentEnv(), func(body map[string]any) *http.Response {
		mu.Lock()
		limits = append(limits, fmt.Sprint(body["max_tokens"]))
		mu.Unlock()
		return inner(body)
	})
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, batchOf("S0", "S1", "S2", "BAD", "S4", "S5")); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	idle(t)
	if !slices.Equal(sizes, []int{2, 2, 2}) || !slices.Equal(limits, []string{"16000", "16000", "16000"}) {
		t.Fatal("calls", sizes, limits)
	}
	var digest sentimentDigest
	json.Unmarshal(invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.Bytes(), &digest)
	symbols := make([]string, 0, len(digest.Items))
	for _, item := range digest.Items {
		symbols = append(symbols, item.Symbol)
	}
	if !slices.Equal(symbols, []string{"S0", "S1", "S4", "S5"}) {
		t.Fatal("successful chunks were not stored in order", digest)
	}
}

func TestSentimentOneInvalidChunkKeepsThePreviousDigest(t *testing.T) {
	var mu sync.Mutex
	sizes := []int{}
	machine, mux := sentimentFixture(t, sentimentEnv(), echo(t, &sizes, &mu))
	sentimentSvc.storeSentiment(t.Context(), sentimentDigest{GeneratedAt: "2026-10-27T08:00:00Z", Items: []sentimentItem{{Symbol: "CL", Bias: "bullish", Summary: "旧摘要", Themes: []string{}, Posts: []sentimentPost{}}}}, time.Hour)
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, batchOf("S0", "S1", "S2", "S3", "S4", "S5", "BAD")); w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	idle(t)
	if got := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "").Body.String(); len(sizes) != 4 || !strings.Contains(got, "旧摘要") || !strings.Contains(got, "S0") {
		t.Fatal("previous digest replaced", sizes, got)
	}
}

func TestSentimentServesADigestStoredBeforePoints(t *testing.T) {
	_, mux := sentimentFixture(t, sentimentEnv(), nil)
	old := `{"generatedAt":"2026-10-27T08:00:00Z","items":[{"symbol":"CL","bias":"bearish","summary":"库存累积压制油价","themes":["库存"],"posts":[{"url":"https://example.com/p","author":"desk","text":"Short"}]}]}`
	sentimentSvc.app.Cache.SetShared(t.Context(), legacySentimentKey, json.RawMessage(old), time.Hour)
	w := invoke(mux, "GET", "/api/sentiment?lang=zh", nil, "", "owner", "")
	if w.Code != 200 || w.Body.String() != old+"\n" {
		t.Fatal(w.Code, w.Body.String())
	}
}
