package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

type requestKey struct{}
type requestInfo struct {
	id, user, route string
	markStream      func()
}

// streamRoutes answer with SSE. They count as streams from the moment the request starts,
// because a handler may set its SSE headers and then wait on the model before writing a byte.
var streamRoutes = map[string]bool{"/api/chat": true, "/api/research/run": true, "/api/live": true}

// MarkStream tells shutdown that this request streams, so it is closed at once instead of
// being left to drain, even before it has written anything.
func MarkStream(ctx context.Context) {
	if info, ok := ctx.Value(requestKey{}).(*requestInfo); ok && info.markStream != nil {
		info.markStream()
	}
}

func RequestID(ctx context.Context) string {
	if info, ok := ctx.Value(requestKey{}).(*requestInfo); ok {
		return info.id
	}
	return ""
}

func Logger(app *App) *slog.Logger {
	if app.Logger != nil {
		return app.Logger
	}
	return slog.Default()
}

// Failure logs bounded classifications, never provider bodies, URLs or tokens. attrs carries
// extra fixed-vocabulary key/value pairs such as a pipeline stage.
func LogFailure(app *App, r *http.Request, code string, err error, attrs ...any) {
	cause := fmt.Sprintf("%T", err)
	if err != nil {
		switch err.Error() {
		case "invalid metered usage", "credit execution could not start", "empty response", "empty model response", "invalid metered charge", "metered stream missing valid usage", "upstream model stream failed", "credit settlement is pending", "credit release is pending":
			cause = err.Error()
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		cause = "deadline_exceeded"
	}
	if errors.Is(err, context.Canceled) {
		cause = "cancelled"
	}
	fields := []any{"request_id", RequestID(r.Context()), "route", r.Pattern, "code", code, "cause", cause}
	if host := failedHost(err); host != "" {
		fields = append(fields, "upstream_host", host)
	}
	fields = append(fields, attrs...)
	Logger(app).Error("request_failed", fields...)
}

// failedHost names the dependency behind err without its path or query, which may carry keys.
func failedHost(err error) string {
	var open *CircuitOpenError
	if errors.As(err, &open) {
		return open.Host
	}
	var request *url.Error
	if errors.As(err, &request) {
		if u, parseErr := url.Parse(request.URL); parseErr == nil {
			return u.Host
		}
	}
	return ""
}

type responseLog struct {
	http.ResponseWriter
	status   int
	tooLarge bool
	lang     Language
	onStream func()
}

func (w *responseLog) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *responseLog) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	if w.onStream != nil && strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		w.onStream()
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *responseLog) Write(p []byte) (int, error) {
	if w.tooLarge {
		return len(p), nil
	}
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(p)
}
func (w *responseLog) FlushError() error {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}
func (w *responseLog) Flush() { _ = w.FlushError() }
func (w *responseLog) rejectBody() {
	if w.status != 0 {
		return
	}
	JSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": w.lang.Text("请求内容过大。", "The request is too large."), "code": "BODY_TOO_LARGE"})
	w.tooLarge = true
}

type requestBody struct {
	io.ReadCloser
	w *responseLog
}

func (b requestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		b.w.rejectBody()
	}
	return n, err
}

func bodyLimit(path string) int64 {
	switch path {
	case "/api/chat":
		return 32 << 20
	case "/api/notes/import":
		return 3 << 20
	case "/api/sentiment/ingest":
		return 256 << 10
	default:
		return 1 << 20
	}
}

func observe(app *App, next http.Handler) http.Handler {
	return http.HandlerFunc(func(raw http.ResponseWriter, r *http.Request) {
		app.inflight.Add(1)
		defer app.inflight.Done()
		id := r.Header.Get("CF-Ray")
		if id == "" || len(id) > 64 || strings.IndexFunc(id, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-')
		}) >= 0 {
			var nonce [16]byte
			_, _ = rand.Read(nonce[:])
			id = hex.EncodeToString(nonce[:])
		}
		info := &requestInfo{id: id}
		ctx, cancel := context.WithCancel(context.WithValue(r.Context(), requestKey{}, info))
		defer cancel()
		r = r.WithContext(ctx)
		w := &responseLog{ResponseWriter: raw, lang: RequestLanguage(r)}
		info.markStream = sync.OnceFunc(func() { app.streams.add(w, cancel) })
		w.onStream = info.markStream
		if streamRoutes[r.URL.Path] || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			info.markStream()
		}
		defer app.streams.remove(w)
		w.Header().Set("X-Request-Id", id)
		start := time.Now()
		defer func() {
			status := w.status
			if status == 0 {
				status = 200
			}
			Logger(app).Info("request", "request_id", id, "method", r.Method, "route", info.route, "status", status, "duration_ms", time.Since(start).Milliseconds(), "user", info.user)
		}()
		defer recoverRequest(app, w, info)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			limit := bodyLimit(r.URL.Path)
			if r.ContentLength > limit {
				w.rejectBody()
				return
			}
			r.Body = requestBody{http.MaxBytesReader(w, r.Body, limit), w}
		}
		next.ServeHTTP(w, r)
	})
}

// recoverRequest turns a handler panic into the standard JSON error and logs the stack once.
// A response that has already started cannot be replaced, so its connection is aborted instead
// of leaving the client with a body that looks complete.
func recoverRequest(app *App, w *responseLog, info *requestInfo) {
	value := recover()
	if value == nil {
		return
	}
	if value == http.ErrAbortHandler {
		panic(value)
	}
	Logger(app).Error("request_panic", "request_id", info.id, "route", info.route, "cause", panicCause(value), "stack", string(debug.Stack()))
	if w.status != 0 {
		panic(http.ErrAbortHandler)
	}
	w.Header().Del("Content-Length")
	JSON(w, http.StatusInternalServerError, map[string]any{"error": w.lang.Text("服务暂时不可用，请稍后重试。", "The service is temporarily unavailable. Please try again later."), "code": "INTERNAL_ERROR", "requestId": info.id})
}

// panicCause names a recovered value without its text: panic values may embed request data, and only runtime errors
// have a fixed vocabulary.
func panicCause(value any) string {
	if runtimeErr, ok := value.(runtime.Error); ok {
		return runtimeErr.Error()
	}
	return fmt.Sprintf("%T", value)
}

func logUser(ctx context.Context, user User) {
	if info, ok := ctx.Value(requestKey{}).(*requestInfo); ok {
		digest := sha256.Sum256([]byte(user.ID))
		info.user = hex.EncodeToString(digest[:8])
	}
}
