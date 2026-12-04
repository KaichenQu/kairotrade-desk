package market

import (
	"kairotrade/internal/core"
	"net/http"
	"strconv"
	"time"
)

// publicRead is only for identity-free snapshot readers, never owner refreshes or bars.
func (s *Service) publicRead(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		maxAge := 5 * time.Minute
		var expiresAt time.Time
		switch r.URL.Path {
		case "/api/spark":
			now := s.now()
			cadence := sparkCadence(now, r.URL.Query().Get("range"))
			maxAge = min(maxAge, cadence)
			// Expire at the slot boundary; retain the fast-session cap for responses cached before it opens.
			if r.URL.Query().Get("range") == "1d" {
				expiresAt = now.UTC().Truncate(cadence).Add(cadence)
				maxAge = min(maxAge, 150*time.Second)
			}
		case "/api/news":
			maxAge = min(maxAge, newsCadence)
		}
		w.Header().Add("Vary", "Accept-Language")
		w.Header().Add("Vary", "Authorization")
		w.Header().Add("Vary", "Cookie")
		anonymous := core.UserFrom(r.Context()).ID == "" && r.Header.Get("Authorization") == "" && r.Header.Get("Cookie") == ""
		handler(&snapshotResponse{ResponseWriter: w, maxAge: int(maxAge.Seconds()), expiresAt: expiresAt, now: s.now, anonymous: anonymous}, r)
	}
}

type snapshotResponse struct {
	http.ResponseWriter
	maxAge    int
	expiresAt time.Time
	now       func() time.Time
	anonymous bool
	wrote     bool
}

func disableSnapshotCache(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	if response, ok := w.(*snapshotResponse); ok {
		response.maxAge = 0
	}
}

func (w *snapshotResponse) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	maxAge := w.maxAge
	if !w.expiresAt.IsZero() {
		maxAge = max(0, min(maxAge, int(w.expiresAt.Sub(w.now()).Seconds())))
	}
	cache := "no-store"
	if status == http.StatusOK && w.anonymous && maxAge > 0 && w.Header().Get("Set-Cookie") == "" {
		cache = "public, max-age=" + strconv.Itoa(maxAge)
	}
	w.Header().Set("Cache-Control", cache)
	w.ResponseWriter.WriteHeader(status)
}

func (w *snapshotResponse) Write(body []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}
