package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kairotrade/internal/core"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// newsCadence is the scheduled news refresh window: one Finnhub call per category per window,
// 4 categories every 2 minutes = 2 calls/min against the free tier's 60 calls/min.
const newsCadence = 2 * time.Minute

const newsHeartbeat = 25 * time.Second

// newsStreamClientLimit caps concurrent news streams per client address (a few tabs and devices behind one NAT).
const newsStreamClientLimit = 6

// newsStreamLimit caps open public news streams per API process; the route is anonymous.
const newsStreamLimit = 1000

func newsCategory(category string) bool {
	return category == "general" || category == "forex" || category == "crypto" || category == "merger"
}

// A news snapshot is stale only after a whole window is missed, not while the current window's fetch is in flight.
func (s *Service) newsStale(value M) bool {
	return missedWindow(value["slot"], s.now(), newsCadence)
}

func (s *Service) newsBody(value M) M {
	out := M{}
	for k, v := range value {
		out[k] = v
	}
	out["cached"] = true
	out["stale"] = s.newsStale(value)
	return out
}

func (s *Service) news(w http.ResponseWriter, r *http.Request) {
	category, ok := query(r, "category", "general")
	if !ok || !newsCategory(category) {
		errJSON(w, 400, core.RequestLanguage(r).Text("新闻分类无效。", "Choose a valid news category."))
		return
	}
	key := s.app.Get("FINNHUB_API_KEY", "")
	if key == "" {
		errJSON(w, 503, core.RequestLanguage(r).Text("新闻服务尚未配置。", "The news feed is not configured."))
		return
	}
	value := s.publicSnapshot(r.Context(), kindNews, category)
	if value == nil {
		core.JSON(w, 503, M{"code": "SNAPSHOT_PENDING", "error": core.RequestLanguage(r).Text("新闻正在准备，请稍后再试。", "News is being updated. Check back shortly."), "retryAfterSeconds": 60})
		return
	}
	core.JSON(w, 200, localizeNews(s.newsBody(value), core.RequestLanguage(r)))
}

// newsUpdate diffs two stored snapshots by article URL. Only additions become a "news" event; a first send or a
// change to an article already shown (a finished translation) resends the whole list as a "snapshot".
func newsUpdate(sent, next M) (string, M) {
	if sent == nil {
		return "snapshot", next
	}
	shown := map[string]any{}
	for _, a := range arr(sent["articles"]) {
		shown[str(obj(a)["url"])] = a
	}
	added := []any{}
	for _, a := range arr(next["articles"]) {
		previous, seen := shown[str(obj(a)["url"])]
		if !seen {
			added = append(added, a)
		} else if !reflect.DeepEqual(previous, a) {
			return "snapshot", next
		}
	}
	if len(added) == 0 {
		return "", nil
	}
	return "news", M{"articles": added, "fetchedAt": next["fetchedAt"]}
}

// newsHub hands the open streams of one category each snapshot the scheduler stores, decoded once per write.
type newsHub struct {
	mu        sync.Mutex
	subs      map[chan M]newsSub
	perClient map[string]int
}

type newsSub struct{ category, client string }

func (h *newsHub) subscribe(category, client string) (chan M, func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs, h.perClient = map[chan M]newsSub{}, map[string]int{}
	}
	if len(h.subs) >= newsStreamLimit || h.perClient[client] >= newsStreamClientLimit {
		return nil, nil, false
	}
	c := make(chan M, 1)
	h.subs[c] = newsSub{category, client}
	h.perClient[client]++
	return c, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs, c)
		if h.perClient[client]--; h.perClient[client] <= 0 {
			delete(h.perClient, client)
		}
	}, true
}

// notify round-trips the stored value through JSON so it matches what a store read returns, then hands it to
// every stream of the category; a stream that has not taken the previous value gets the newer one instead.
func (h *newsHub) notify(category string, value M) {
	body, err := json.Marshal(value)
	var decoded M
	if err != nil || json.Unmarshal(body, &decoded) != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c, sub := range h.subs {
		if sub.category != category {
			continue
		}
		select {
		case <-c:
		default:
		}
		c <- decoded
	}
}

func (s *Service) newsStream(w http.ResponseWriter, r *http.Request) {
	lang := core.RequestLanguage(r)
	category, ok := query(r, "category", "general")
	if !ok || !newsCategory(category) {
		errJSON(w, 400, lang.Text("新闻分类无效。", "Choose a valid news category."))
		return
	}
	if s.app.Get("FINNHUB_API_KEY", "") == "" {
		errJSON(w, 503, lang.Text("新闻服务尚未配置。", "The news feed is not configured."))
		return
	}
	updates, unsubscribe, ok := s.newsFeed.subscribe(category, core.ClientIP(r))
	if !ok {
		w.Header().Set("Retry-After", "60")
		core.JSON(w, 429, M{"error": lang.Text("实时新闻连接已满，请稍后再试。", "The live news feed has reached its connection limit. Please try again shortly."), "code": "NEWS_STREAM_LIMIT"})
		return
	}
	defer unsubscribe()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)
	if rc.Flush() != nil {
		return
	}
	var sent M
	stale := false
	write := func(event string, data M) bool {
		body, err := json.Marshal(data)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	send := func(value M) bool {
		if value == nil {
			return true
		}
		event, data := newsUpdate(sent, value)
		if event == "" {
			return true
		}
		if event == "snapshot" {
			data = s.newsBody(value)
		}
		sent, stale = value, s.newsStale(value)
		data["stale"] = stale
		return write(event, localizeNews(data, lang))
	}
	if !send(s.publicSnapshot(r.Context(), kindNews, category)) {
		return
	}
	heartbeat := time.NewTicker(s.newsBeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case value := <-updates:
			if !send(value) {
				return
			}
		case <-heartbeat.C:
			// A source that stops updating turns stale without any news event to carry the flag.
			if sent != nil && s.newsStale(sent) != stale {
				stale = !stale
				if !write("status", M{"stale": stale}) {
					return
				}
				continue
			}
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

func (s *Service) loadNews(ctx context.Context, category string) (core.CacheResult[M], error) {
	return core.Remember(ctx, s.app.Cache, "market:news:"+category, core.CacheOptions{TTL: time.Minute, StaleTTL: time.Hour, LockTTL: 10 * time.Second}, func(ctx context.Context) (M, error) {
		var raw []any
		fetchCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		e := s.finnhubJSON(fetchCtx, "/news", url.Values{"category": {category}}, &raw)
		if e != nil {
			return nil, e
		}
		if raw == nil {
			return nil, errors.New("Invalid news source response")
		}
		// Newest first, one row per URL: Finnhub can list the same story twice in one response.
		sort.SliceStable(raw, func(i, j int) bool { return n(obj(raw[i])["datetime"]) > n(obj(raw[j])["datetime"]) })
		articles := []any{}
		seen := map[string]bool{}
		for _, a := range raw {
			v := obj(a)
			title, tok := v["headline"].(string)
			target, uok := v["url"].(string)
			if !tok || !uok || seen[target] {
				continue
			}
			seen[target] = true
			sources := []string{}
			if source := str(v["source"]); source != "" {
				sources = append(sources, source)
			}
			var published any
			if t, ok := number(v["datetime"]); ok && t > 0 && t*1000 <= 8.64e15 {
				published = iso(time.UnixMilli(int64(t * 1000)))
			}
			var ticker, image any
			if str(v["related"]) != "" {
				ticker = v["related"]
			}
			if str(v["image"]) != "" {
				image = v["image"]
			}
			articles = append(articles, M{"title": title, "description": str(v["summary"]), "sources": sources, "url": target, "published_at": published, "ticker": ticker, "image_url": image})
			if len(articles) == 12 {
				break
			}
		}
		return M{"articles": articles, "fetchedAt": s.now().UnixMilli()}, nil
	})
}

// tagNewsTickers sets each article's tickers: the translator's suggestions, then Finnhub's comma-separated
// related symbols, keeping only symbols in the SEC directory or newsIndexETFs, deduped and capped at 4.
// With no directory snapshot yet, only the index funds pass.
func (s *Service) tagNewsTickers(ctx context.Context, articles []any) {
	known := obj(s.publicSnapshot(ctx, kindSECTickers, "us")["tickers"])
	for _, raw := range articles {
		a := obj(raw)
		tickers := []string{}
		for _, candidate := range append(tickerCandidates(a["tickers"]), relatedTickers(a)...) {
			symbol := candidate.(string)
			if (known[symbol] != nil || slices.Contains(newsIndexETFs, symbol)) && !slices.Contains(tickers, symbol) && len(tickers) < 4 {
				tickers = append(tickers, symbol)
			}
		}
		a["tickers"] = tickers
		// A judgement about a symbol the article does not carry would label it with a ticker nobody can open.
		if subject := str(a["subject"]); subject != "market" && !slices.Contains(tickers, subject) {
			delete(a, "tone")
			delete(a, "subject")
		}
	}
}

// Scheduled news stores the original and its Chinese translation in the same article.
func localizeNews(value M, lang core.Language) M {
	out := maps.Clone(value)
	articles := make([]any, 0, len(arr(value["articles"])))
	englishStatus := "translated"
	for _, raw := range arr(value["articles"]) {
		article := maps.Clone(obj(raw))
		status := str(article["translation_status"])
		if lang == core.English {
			original, hasOriginal := article["original_title"]
			description := str(article["original_description"])
			if !hasOriginal && status == "" {
				// Raw snapshots written before translation stored the original as title and description.
				original, description = article["title"], str(article["description"])
			}
			title := strings.TrimSpace(str(original))
			if title != "" && !chineseText(title, 240) {
				if chineseText(description, 800) {
					description = ""
				}
				article["title"], article["description"] = title, description
				status = "translated"
			} else if status != "pending" {
				status = "unavailable"
			}
		}
		switch status {
		case "pending":
			article["title"], article["description"] = newsTranslationWaiting.Text(lang), ""
			englishStatus = "pending"
		case "unavailable":
			article["title"], article["description"] = newsTranslationUnavailable.Text(lang), ""
			if englishStatus != "pending" {
				englishStatus = "unavailable"
			}
		}
		article["translation_status"] = status
		articles = append(articles, article)
	}
	out["articles"] = articles
	if lang == core.English {
		if _, ok := out["translationStatus"]; ok {
			out["translationStatus"] = englishStatus
			if englishStatus == "translated" {
				delete(out, "retryAfterMs")
			}
		}
		delete(out, "translationReason")
		delete(out, "translationMessage")
	} else if reason := str(out["translationReason"]); reason != "" {
		out["translationMessage"] = translationMessages[reason].Text(lang)
	}
	return out
}
