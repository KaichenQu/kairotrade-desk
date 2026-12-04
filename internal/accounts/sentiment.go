package accounts

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"kairotrade/internal/market"
)

// Read only for one release while existing owner digests expire.
const legacySentimentKey = "sentiment:digest"

func (s *Service) sentimentKey() (string, error) {
	owner := s.app.Get("OWNER_USER_ID", "")
	if owner == "" {
		owner = strings.ToLower(strings.TrimSpace(s.app.Get("OWNER_EMAIL", "")))
	}
	return core.PrivateKey(owner, "sentiment", "digest")
}

var sentimentBiases = map[string]bool{"bullish": true, "bearish": true, "neutral": true, "mixed": true}

// sentimentTones colors a point or a post gist; "mixed" belongs to a whole item only.
var sentimentTones = map[string]bool{"bullish": true, "bearish": true, "neutral": true}

const sentimentSystem = `You are a trading-desk analyst. The user message is JSON {"items":[{"symbol","posts":[{"i","author","text","at"}]}]} holding recent public posts about each symbol; "i" numbers the posts within their item.
For each item, using only that item's posts, return:
- "bias": one of "bullish", "bearish", "neutral", "mixed";
- "points": 2 to 4 bullets, each {"tone","text","textEn"}. "tone" is "bullish", "bearish" or "neutral" for what the bullet means for the price. "text" is Simplified Chinese, at most 28 characters, one concrete view or fact from the posts (a price level, a catalyst, a number), never speculating beyond the posts, no full stop. "textEn" expresses the same point in English, at most 90 characters;
- "themes": at most 5 short themes, each at most 12 Chinese characters; "themesEn" gives the same themes in English, at most 36 characters each;
- "posts": one entry per input post, {"i","tone","gist","gistEn","onTopic"}, with "i" copied from that post, "tone" that post's own stance as above, "gist" one line of Simplified Chinese, at most 40 characters, saying what the post claims; "gistEn" states the same claim in English, at most 120 characters, and "onTopic" a boolean: true when the post is mainly about this item's symbol or makes a concrete claim about it, false when the symbol is only listed alongside others or the post is mainly about something else. When unsure, use true.
Build "bias" and "points" from the on-topic posts only; off-topic posts must not shape them.
An item with no posts gets "neutral", one neutral point such as "讨论很少", with "textEn": "Little discussion", and empty "themes", "themesEn", and "posts".
Never name the analysis model or its vendor. Reply with JSON only: {"items":[{"symbol","bias","points","themes","themesEn","posts"}]}, exactly one entry per input item, in input order, with the symbol copied unchanged.`

// sentimentOutputLimit covers reasoning and bilingual JSON. Chinese-only three-symbol calls have used 11,599 tokens.
const sentimentOutputLimit = 16000

// sentimentChunk limits bilingual output and caps the impact of a failed call.
const sentimentChunk = 2

// sentimentTimeout bounds one background analysis beyond the default completion timeout.
const sentimentTimeout = 5 * time.Minute

// sentimentPost is one raw post. The collector supplies zh (a Simplified Chinese translation) and the
// engagement counts when it has them; pointers keep a real 0 apart from an absent count.
type sentimentPost struct {
	URL     string `json:"url"`
	Author  string `json:"author"`
	Text    string `json:"text"`
	At      string `json:"at,omitempty"`
	Zh      string `json:"zh,omitempty"`
	Likes   *int64 `json:"likes,omitempty"`
	Reposts *int64 `json:"reposts,omitempty"`
	Views   *int64 `json:"views,omitempty"`
	// Gist, Tone and OffTopic are written by the analysis, never by the collector.
	Gist     string `json:"gist,omitempty"`
	GistEn   string `json:"gistEn,omitempty"`
	Tone     string `json:"tone,omitempty"`
	OffTopic bool   `json:"offTopic,omitempty"`
}

type sentimentPoint struct {
	Tone   string `json:"tone"`
	Text   string `json:"text"`
	TextEn string `json:"textEn,omitempty"`
}

// Summary is set only on digests stored before points existed; the UI falls back to it.
type sentimentItem struct {
	Symbol   string           `json:"symbol"`
	Bias     string           `json:"bias"`
	Summary  string           `json:"summary,omitempty"`
	Points   []sentimentPoint `json:"points,omitempty"`
	Themes   []string         `json:"themes"`
	ThemesEn []string         `json:"themesEn,omitempty"`
	Posts    []sentimentPost  `json:"posts"`
}

type sentimentDigest struct {
	GeneratedAt string          `json:"generatedAt,omitempty"`
	Items       []sentimentItem `json:"items"`
}

type sentimentInput struct {
	Symbol string          `json:"symbol"`
	Posts  []sentimentPost `json:"posts"`
}

// sentimentBatch is the ingest body: raw posts only; the server writes the analysis.
type sentimentBatch struct {
	Lang        string           `json:"lang,omitempty"`
	GeneratedAt string           `json:"generatedAt"`
	Items       []sentimentInput `json:"items"`
}

func runes(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(s)
	return n >= lo && n <= hi
}

// canonicalTime re-formats an RFC3339 value; Parse also accepts a comma before fractional seconds, which browsers reject.
func canonicalTime(raw string) (string, bool) {
	t, err := time.Parse(time.RFC3339, raw)
	return t.Format(time.RFC3339), err == nil
}

func (b *sentimentBatch) validate() error {
	generated, ok := canonicalTime(b.GeneratedAt)
	if !ok {
		return errors.New("generatedAt must be RFC3339")
	}
	b.GeneratedAt = generated
	if len(b.Items) > 30 {
		return errors.New("items holds at most 30 entries")
	}
	for i := range b.Items {
		item := &b.Items[i]
		item.Symbol = strings.ToUpper(strings.TrimSpace(item.Symbol))
		if !market.ValidPublicSymbol(item.Symbol) {
			return fmt.Errorf("items[%d].symbol must be a valid ticker", i)
		}
		item.Symbol = sentimentSymbol(item.Symbol)
		if !market.ValidPublicSymbol(item.Symbol) {
			return fmt.Errorf("items[%d].symbol must be a valid ticker", i)
		}
		if len(item.Posts) > 10 {
			return fmt.Errorf("items[%d].posts holds at most 10 entries", i)
		}
		for j, post := range item.Posts {
			link, err := url.Parse(post.URL)
			if len(post.URL) > 300 || err != nil || link.Scheme != "https" || link.Hostname() == "" || link.User != nil {
				return fmt.Errorf("items[%d].posts[%d].url must be an https link of at most 300 characters", i, j)
			}
			if !runes(post.Author, 1, 40) || utf8.RuneCountInString(post.Text) > 280 {
				return fmt.Errorf("items[%d].posts[%d] author must be 1-40 and text at most 280 characters", i, j)
			}
			if post.Gist != "" || post.GistEn != "" || post.Tone != "" || post.OffTopic {
				return fmt.Errorf("items[%d].posts[%d] must not carry gist, tone or offTopic", i, j)
			}
			if utf8.RuneCountInString(post.Zh) > 400 {
				return fmt.Errorf("items[%d].posts[%d].zh must be at most 400 characters", i, j)
			}
			for _, count := range []*int64{post.Likes, post.Reposts, post.Views} {
				if count != nil && *count < 0 {
					return fmt.Errorf("items[%d].posts[%d] likes, reposts and views must not be negative", i, j)
				}
			}
			if post.At != "" {
				at, ok := canonicalTime(post.At)
				if !ok {
					return fmt.Errorf("items[%d].posts[%d].at must be RFC3339", i, j)
				}
				item.Posts[j].At = at
			}
		}
		if item.Posts == nil {
			item.Posts = []sentimentPost{}
		}
	}
	return nil
}

var errAnalysisInvalid = errors.New("ANALYSIS_INVALID")

// analyse splits the batch into chunks of sentimentChunk symbols, analyses them concurrently so the whole
// batch stays inside sentimentTimeout. Successful chunks remain usable when another fails.
func (s *Service) analyse(ctx context.Context, batch sentimentBatch) (sentimentDigest, error) {
	digest := sentimentDigest{GeneratedAt: batch.GeneratedAt, Items: []sentimentItem{}}
	chunks := slices.Collect(slices.Chunk(batch.Items, sentimentChunk))
	parts, errs := make([][]sentimentItem, len(chunks)), make([]error, len(chunks))
	var wg sync.WaitGroup
	for i, chunk := range chunks {
		wg.Go(func() { parts[i], errs[i] = s.analyseChunk(ctx, chunk) })
	}
	wg.Wait()
	for _, part := range parts {
		digest.Items = append(digest.Items, part...)
	}
	return digest, errors.Join(errs...)
}

// analyseChunk makes one JSON-mode completion. A reply that misses an item or breaks an item's symbol, bias or themes
// is rejected whole; a single invalid point or post gist is dropped and the rest kept.
func (s *Service) analyseChunk(ctx context.Context, items []sentimentInput) ([]sentimentItem, error) {
	type promptPost struct {
		I      int    `json:"i"`
		Author string `json:"author"`
		Text   string `json:"text"`
		At     string `json:"at,omitempty"`
	}
	type promptItem struct {
		Symbol string       `json:"symbol"`
		Posts  []promptPost `json:"posts"`
	}
	prompt := struct {
		Items []promptItem `json:"items"`
	}{}
	for _, item := range items {
		posts := []promptPost{}
		for i, post := range item.Posts {
			posts = append(posts, promptPost{i, post.Author, post.Text, post.At})
		}
		prompt.Items = append(prompt.Items, promptItem{item.Symbol, posts})
	}
	raw, err := json.Marshal(prompt)
	if err != nil {
		return nil, err
	}
	model := s.app.Get("SENTIMENT_MODEL", "deepseek-v4-pro")
	client := llm.New(s.app).WithCompletionTimeout(sentimentTimeout)
	started, status := time.Now(), "analysed"
	data, usage, err := client.Complete(ctx, sentimentSystem, []any{map[string]any{"role": "user", "content": string(raw)}}, client.SiteModel(model), sentimentOutputLimit, true)
	defer func() {
		core.Logger(s.app).Info("sentiment_analysis", "model", model, "items", len(items), "status", status, "prompt_tokens", usage.PromptTokens, "completion_tokens", usage.CompletionTokens, "duration_ms", time.Since(started).Milliseconds())
	}()
	if err != nil {
		status = "unavailable"
		return nil, err
	}
	// Points and posts stay raw so one malformed entry drops alone instead of failing the decode.
	var reply struct {
		Items []struct {
			Symbol   string            `json:"symbol"`
			Bias     string            `json:"bias"`
			Points   []json.RawMessage `json:"points"`
			Themes   []string          `json:"themes"`
			ThemesEn []string          `json:"themesEn"`
			Posts    []json.RawMessage `json:"posts"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(llm.Text(data)), &reply) != nil || len(reply.Items) != len(items) {
		status = "invalid"
		if usage.CompletionTokens >= sentimentOutputLimit {
			status = "truncated"
		}
		return nil, errAnalysisInvalid
	}
	out := []sentimentItem{}
	for i, got := range reply.Items {
		valid := strings.EqualFold(strings.TrimSpace(got.Symbol), items[i].Symbol) && sentimentBiases[got.Bias] && len(got.Themes) <= 5
		for _, theme := range got.Themes {
			valid = valid && runes(theme, 1, 24)
		}
		if !valid {
			status = "invalid"
			return nil, errAnalysisInvalid
		}
		if got.Themes == nil {
			got.Themes = []string{}
		}
		// The limits allow half again the prompt's 28 and 40 characters, since digits and Latin letters count one each.
		var points []sentimentPoint
		for _, raw := range got.Points {
			var point sentimentPoint
			if json.Unmarshal(raw, &point) == nil && sentimentTones[point.Tone] && runes(strings.TrimSpace(point.Text), 1, 42) && len(points) < 4 {
				point.Text = strings.TrimSpace(point.Text)
				point.TextEn = validSentimentEnglish(point.TextEn, 90)
				points = append(points, point)
			}
		}
		// The first valid gist for a post index wins.
		posts := slices.Clone(items[i].Posts)
		for _, raw := range got.Posts {
			var gist struct {
				I      *int   `json:"i"`
				Tone   string `json:"tone"`
				Gist   string `json:"gist"`
				GistEn string `json:"gistEn"`
				// Raw, so a non-boolean value is ignored instead of failing the entry.
				OnTopic json.RawMessage `json:"onTopic"`
			}
			if json.Unmarshal(raw, &gist) != nil || gist.I == nil || *gist.I < 0 || *gist.I >= len(posts) || posts[*gist.I].Gist != "" || !sentimentTones[gist.Tone] || !runes(strings.TrimSpace(gist.Gist), 1, 60) {
				continue
			}
			posts[*gist.I].Gist, posts[*gist.I].Tone = strings.TrimSpace(gist.Gist), gist.Tone
			posts[*gist.I].GistEn = validSentimentEnglish(gist.GistEn, 120)
			posts[*gist.I].OffTopic = string(gist.OnTopic) == "false"
		}
		themesEn := []string{}
		for _, theme := range got.ThemesEn[:min(len(got.ThemesEn), 5)] {
			if theme = validSentimentEnglish(theme, 36); theme != "" {
				themesEn = append(themesEn, theme)
			}
		}
		out = append(out, sentimentItem{Symbol: items[i].Symbol, Bias: got.Bias, Points: points, Themes: got.Themes, ThemesEn: themesEn, Posts: posts})
	}
	return out, nil
}

func validSentimentEnglish(text string, maxChars int) string {
	text = strings.TrimSpace(text)
	if runes(text, 1, maxChars) && !strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return text
	}
	return ""
}

// Localize the generated copy while retaining original quotes in each post.
func (digest *sentimentDigest) localize(lang core.Language) {
	for i := range digest.Items {
		item := &digest.Items[i]
		if lang == core.English {
			item.Summary = validSentimentEnglish(item.Summary, 400)
			item.Points = slices.DeleteFunc(item.Points, func(point sentimentPoint) bool {
				return point.TextEn == "" && validSentimentEnglish(point.Text, 90) == ""
			})
			if len(item.ThemesEn) != 0 {
				item.Themes = item.ThemesEn
			} else {
				item.Themes = slices.DeleteFunc(item.Themes, func(theme string) bool { return validSentimentEnglish(theme, 36) == "" })
			}
		}
		item.ThemesEn = nil
		for i := range item.Points {
			point := &item.Points[i]
			if lang == core.English && point.TextEn != "" {
				point.Text = point.TextEn
			}
			point.TextEn = ""
		}
		for i := range item.Posts {
			post := &item.Posts[i]
			if lang == core.English {
				if post.GistEn != "" {
					post.Gist = post.GistEn
				} else {
					post.Gist = validSentimentEnglish(post.Gist, 120)
				}
			}
			post.GistEn = ""
		}
	}
}

// sentimentMachine authenticates the scanning job. Both machine routes are public, so no user session exists here.
func (s *Service) sentimentMachine(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	token := s.app.Get("SENTIMENT_INGEST_TOKEN", "")
	if token == "" {
		fail(w, 503, core.RequestLanguage(r).Text("情绪数据接收尚未配置。", "Sentiment ingest is not configured"))
		return false
	}
	expected := sha256.Sum256([]byte("Bearer " + token))
	supplied := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	if subtle.ConstantTimeCompare(expected[:], supplied[:]) != 1 {
		fail(w, 401, core.RequestLanguage(r).Text("情绪数据接收凭证无效。", "Invalid sentiment token"))
		return false
	}
	return true
}

// logCause drops the request URL from transport errors: owner lookups carry the owner's email in the query.
func logCause(err error) string {
	var request *url.Error
	if errors.As(err, &request) {
		return request.Op + ": " + request.Err.Error()
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Service) sentimentTargets(w http.ResponseWriter, r *http.Request) {
	if !s.sentimentMachine(w, r) {
		return
	}
	scope := r.URL.Query().Get("scope")
	if scope != "" && scope != "owner" && scope != "base" {
		fail(w, 400, core.RequestLanguage(r).Text("请选择有效的观察范围。", "Invalid sentiment scope"))
		return
	}
	if scope == "base" {
		symbols, err := s.sentimentBase(r.Context())
		if err != nil {
			fail(w, 503, core.RequestLanguage(r).Text("情绪观察标的暂不可用。", "Sentiment targets are unavailable"))
			return
		}
		pending, err := s.sentimentDemand(r.Context(), nil, false)
		if err != nil {
			fail(w, 503, core.RequestLanguage(r).Text("情绪观察标的暂不可用。", "Sentiment targets are unavailable"))
			return
		}
		for _, symbol := range pending {
			if !slices.Contains(symbols, symbol) {
				symbols = append(symbols, symbol)
			}
		}
		core.JSON(w, 200, map[string]any{"symbols": symbols})
		return
	}
	owner, err := s.resolveOwnerID(r.Context())
	if err != nil || !s.enabled() {
		core.Logger(s.app).Warn("sentiment_owner_unresolved", "cause", logCause(err), "enabled", s.enabled())
		fail(w, 503, core.RequestLanguage(r).Text("尚未设置负责人的自选列表。", "Owner watchlist is not configured"))
		return
	}
	rows, err := s.sb(r.Context(), "GET", "watchlist?"+query(map[string]string{"select": "symbol", "user_id": "eq." + owner, "order": "sort.asc,created_at.asc"}), nil, "")
	if err != nil {
		core.Logger(s.app).Warn("sentiment_watchlist_failed", "cause", logCause(err))
		fail(w, 503, core.RequestLanguage(r).Text("负责人的自选列表暂不可用。", "Owner watchlist is unavailable"))
		return
	}
	symbols, seen := []string{}, map[string]bool{}
	for _, row := range core.Array(rows) {
		if symbol := core.String(core.Object(row)["symbol"]); symbol != "" && !seen[symbol] {
			seen[symbol] = true
			symbols = append(symbols, symbol)
		}
	}
	core.JSON(w, 200, map[string]any{"symbols": symbols})
}

func (s *Service) sentimentIngest(w http.ResponseWriter, r *http.Request) {
	if !s.sentimentMachine(w, r) {
		return
	}
	var batch sentimentBatch
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&batch)
	var extra any
	if err == nil && decoder.Decode(&extra) != io.EOF {
		err = errors.New("body must be one JSON object")
	}
	if err == nil {
		r = core.WithRequestLanguage(r, batch.Lang)
		err = batch.validate()
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	s.mu.Lock()
	if s.analysing {
		s.mu.Unlock()
		coded(w, 409, core.RequestLanguage(r).Text("情绪分析正在运行，请稍后重试。", "A sentiment analysis is already running"), "ANALYSIS_RUNNING")
		return
	}
	s.analysing = true
	s.mu.Unlock()
	// The request context ends with this response. The server's BaseContext is cancelled on shutdown, so the work follows that.
	base := context.Background()
	if server, ok := r.Context().Value(http.ServerContextKey).(*http.Server); ok && server.BaseContext != nil {
		base = server.BaseContext(nil)
	}
	go s.ingestAnalysis(base, batch)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Service) ingestAnalysis(base context.Context, batch sentimentBatch) {
	defer func() {
		s.mu.Lock()
		s.analysing = false
		s.mu.Unlock()
		if p := recover(); p != nil {
			core.Logger(s.app).Error("sentiment_analysis_failed", "cause", fmt.Sprint(p))
		}
	}()
	ctx, cancel := context.WithTimeout(base, sentimentTimeout)
	defer cancel()
	digest, err := s.analyse(ctx, batch)
	if err != nil {
		core.Logger(s.app).Warn("sentiment_analysis_failed", "cause", logCause(err))
	}
	if len(digest.Items) == 0 {
		return
	}
	// Successful chunks get the store lock's separate two-second budget after an analysis timeout.
	if err := s.storeSentiment(context.WithoutCancel(ctx), digest, sentimentTTL); err != nil {
		core.Logger(s.app).Warn("sentiment_store_failed", "cause", logCause(err))
	}
}
