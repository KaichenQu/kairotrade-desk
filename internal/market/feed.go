package market

import (
	"context"
	"kairotrade/internal/core"
	"net/http"
	"net/url"
	"time"
)

func FeedURL(app *core.App, path string, values url.Values) string {
	u, e := url.Parse(app.Get("TV_SERVICE_URL", "http://127.0.0.1:8001"))
	if e != nil {
		return ""
	}
	u.Path = path
	u.RawQuery = values.Encode()
	return u.String()
}

func (s *Service) sidecar(path string, values url.Values) string { return FeedURL(s.app, path, values) }

// The market-data sidecar is the operator's to fix: the page says it is unavailable, the log names the step.
func (s *Service) feedUnavailable(w http.ResponseWriter, r *http.Request, stage string) {
	core.Logger(s.app).Warn("feed_unavailable", "stage", stage)
	core.JSON(w, 502, M{"error": core.RequestLanguage(r).Text("行情服务暂不可用。", "The market feed is temporarily unavailable."), "code": "FEED_UNAVAILABLE"})
}

func (s *Service) token(w http.ResponseWriter, r *http.Request) {
	var data M
	if e := s.getJSON(r.Context(), s.sidecar("/token", url.Values{}), 8*time.Second, &data); e != nil {
		s.feedUnavailable(w, r, "token")
		return
	}
	core.JSON(w, 200, data)
}

func (s *Service) live(w http.ResponseWriter, r *http.Request) {
	symbol, a := query(r, "symbol", "")
	exchange, b := query(r, "exchange", "")
	interval, c := query(r, "interval", "5m")
	if !a || !b || !c || !instrumentRE.MatchString(symbol) || !exchangeRE.MatchString(exchange) || intervals[interval] == "" {
		errJSON(w, 400, core.RequestLanguage(r).Text("请输入有效的标的、交易所和 K 线周期。", "Enter a valid symbol, exchange, and chart interval."))
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	target := s.sidecar("/live", url.Values{"symbol": {symbol}, "exchange": {exchange}, "interval": {interval}})
	request, e := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if e != nil {
		s.feedUnavailable(w, r, "request")
		return
	}
	request.Header.Set("Accept", "text/event-stream")
	client := *s.app.Client
	client.Timeout = 0
	upstream, e := client.Do(request)
	if e != nil {
		s.feedUnavailable(w, r, "connect")
		return
	}
	upstream.Body = core.IdleBody(upstream.Body, cancel, 45*time.Second)
	defer upstream.Body.Close()
	if upstream.StatusCode != 200 {
		s.feedUnavailable(w, r, "status")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	buf := make([]byte, 8192)
	for {
		n, e := upstream.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if e != nil {
			return
		}
	}
}
