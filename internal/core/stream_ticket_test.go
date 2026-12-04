package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStreamTicketsExpireReplayAndBoundCapacity(t *testing.T) {
	s := &streamTickets{}
	now := time.Now()
	token, ok := s.issue(User{ID: "alice"}, now)
	if !ok {
		t.Fatal("issue")
	}
	if user, ok := s.consume(token, now); !ok || user.ID != "alice" {
		t.Fatal("owner")
	}
	if _, ok := s.consume(token, now); ok {
		t.Fatal("replay")
	}
	token, _ = s.issue(User{ID: "alice"}, now)
	if _, ok := s.consume(token, now.Add(30*time.Second)); ok {
		t.Fatal("expiry")
	}
	for i := 0; i < 4; i++ {
		if _, ok := s.issue(User{ID: "alice"}, now); !ok {
			t.Fatal("early cap")
		}
	}
	if _, ok := s.issue(User{ID: "alice"}, now); ok {
		t.Fatal("unbounded")
	}
	if _, ok := s.issue(User{ID: "alice"}, now.Add(time.Minute)); !ok {
		t.Fatal("expired capacity")
	}
}

func TestStreamTicketHTTPBoundary(t *testing.T) {
	app := &App{Env: map[string]string{"SUPABASE_JWT_SECRET": "test-secret"}}
	handler := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		JSON(w, 200, map[string]any{"user": UserFrom(r.Context()).ID})
	}))
	jwt := signedJWT(t, "HS256", map[string]any{"sub": "alice", "exp": time.Now().Add(time.Minute).Unix()}, "test-secret")
	call := func(method, path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/api/live/ticket", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := call("POST", "/api/live/ticket", jwt)
	var data map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &data)
	ticket, _ := data["ticket"].(string)
	if w.Code != 200 || len(ticket) != 64 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/notes?ticket="+ticket, ""); w.Code != 401 {
		t.Fatal("wrong scope", w.Code)
	}
	if w := call("GET", "/api/live?ticket="+ticket, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/live?ticket="+ticket, ""); w.Code != 401 {
		t.Fatal("replay", w.Code)
	}
	if w := call("GET", "/api/live?token="+jwt, ""); w.Code != 401 {
		t.Fatal("query token accepted", w.Code)
	}
}

func TestAnonymousPreviewTicketHasExplicitAccountRequirement(t *testing.T) {
	app := &App{Env: map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true"}}
	handler := Handler(app, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("ticket fell through to router") }))
	r := httptest.NewRequest("POST", "http://127.0.0.1:3000/api/live/ticket", nil)
	r.RemoteAddr = "127.0.0.1:55432"
	r.Header.Set("Origin", "http://127.0.0.1:5174")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 401 || body["code"] != "AUTH_REQUIRED" {
		t.Fatal(w.Code, w.Body.String())
	}
}
