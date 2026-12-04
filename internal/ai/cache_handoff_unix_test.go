//go:build darwin || linux

package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestChatCompletedFlightHandoffReplaysWithoutPaidGeneration(t *testing.T) {
	var calls, charged atomic.Int32
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		n := calls.Add(1)
		return textStream(fmt.Sprintf("response%d", n)), nil
	})
	observeSettlement(s.app, func(context.Context, string, bool, bool) { charged.Add(1) })
	body := M{"messages": []any{M{"role": "user", "content": "OHLC"}}, "cacheKey": "NVDA-1d-2026-10-24"}
	prime := invoke(mux, "POST", "/api/chat", body, "owner")
	if !strings.Contains(prime.Body.String(), "response1") {
		t.Fatal(prime.Body.String())
	}
	files, e := filepath.Glob(filepath.Join(s.app.Root, "cache", "daily-reads", "*.json"))
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	path := files[0]
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	// Hold the late request's first cache read at EOF while another request
	// completes a generation. It must recheck the new atomic file at ownership.
	if e = syscall.Mkfifo(path, 0600); e != nil {
		t.Fatal(e)
	}
	late := make(chan *httptest.ResponseRecorder, 1)
	go func() { late <- invoke(mux, "POST", "/api/chat", body, "owner") }()
	var fd int
	deadline := time.Now().Add(time.Second)
	for {
		fd, e = syscall.Open(path, syscall.O_WRONLY|syscall.O_NONBLOCK, 0600)
		if e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("late request never opened first cache read", e)
		}
		time.Sleep(time.Millisecond)
	}
	writer := os.NewFile(uintptr(fd), "stale-cache-read")
	defer writer.Close()
	if _, e = writer.Write([]byte("{}")); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	first := invoke(mux, "POST", "/api/chat", body, "owner")
	if first.Code != 200 || !strings.Contains(first.Body.String(), "response2") {
		t.Fatal(first.Code, first.Body.String())
	}
	writer.Close()
	select {
	case second := <-late:
		if second.Code != 200 || !strings.Contains(second.Body.String(), "response2") || !strings.Contains(second.Body.String(), "[DONE]") {
			t.Fatal(second.Code, second.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("late cache replay did not finish")
	}
	if calls.Load() != 2 || charged.Load() != 2 {
		t.Fatalf("priming plus one new generation should be paid: model=%d charged=%d", calls.Load(), charged.Load())
	}
}
