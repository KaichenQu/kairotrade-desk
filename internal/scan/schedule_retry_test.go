package scan

import (
	"bytes"
	"context"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
	"kairotrade/internal/market"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFailedSlotsKeepThreeSpacedAttemptsAcrossRestart(t *testing.T) {
	s, f, source := fixtureService(t)
	redis := miniredis.RunT(t)
	f.app.Cache.Close()
	f.app.Cache = core.NewCache("redis://" + redis.Addr())
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	now := s.now()
	s.now = func() time.Time { return now }
	s.free = &fakeCommenter{reply: goodReply()}
	f.failSave = true
	start := now
	for i, minutes := range []int{0, 1, 14, 15, 16, 29, 30, 31, 200} {
		now = start.Add(time.Duration(minutes) * time.Minute)
		if i == 3 {
			app := &core.App{Env: f.app.Env, Client: f.app.Client, Logger: f.app.Logger, Cache: core.NewCache("redis://" + redis.Addr())}
			defer app.Cache.Close()
			next := New(app, source, nil)
			next.now = s.now
			next.free = s.free
			s = next
		}
		s.refresh(context.Background())
		want := 1
		if minutes >= 15 {
			want = 2
		}
		if minutes >= 30 {
			want = 3
		}
		if source.calls != want || f.reserveCalls != 0 {
			t.Fatal(minutes, source.calls, f.reserveCalls)
		}
	}
	if f.saved != nil || strings.Count(logs.String(), "scan_slot_abandoned") != 1 || strings.Count(logs.String(), "class=save") != 3 {
		t.Fatal(f.saved, logs.String())
	}
}
func TestScanFailureClassesAndCalendarWarning(t *testing.T) {
	for _, class := range []string{"compute", "deadline", "save", "telegram"} {
		t.Run(class, func(t *testing.T) {
			s, f, source := fixtureService(t)
			var logs bytes.Buffer
			f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			switch class {
			case "compute":
				source.err = errors.New("private provider response")
			case "deadline":
				source.err = context.DeadlineExceeded
			case "save":
				f.failSave = true
			case "telegram":
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
				defer server.Close()
				s.telegramURL = server.URL
				f.app.Env["TELEGRAM_BOT_TOKEN"] = "fixture"
				f.app.Env["TELEGRAM_CHAT_ID"] = "fixture"
			}
			s.refresh(context.Background())
			event := "scan_run_failed"
			cause := strings.Contains(logs.String(), "class="+class)
			if class == "telegram" {
				event = "scan_telegram_failed"
				cause = !strings.Contains(logs.String(), "scan_run_failed")
			}
			if !strings.Contains(logs.String(), event) || !cause || strings.Contains(logs.String(), "private provider response") {
				t.Fatal(logs.String())
			}
		})
	}
	s, f, _ := fixtureService(t)
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.now = func() time.Time { return local(t, "2028-01-03", "16:20") }
	s.refresh(context.Background())
	s.refresh(context.Background())
	if strings.Count(logs.String(), "scan_calendar_unavailable") != 1 {
		t.Fatal(logs.String())
	}
}

func TestSchedulerUsesCalendarYearRange(t *testing.T) {
	first, last := market.EquityCalendarYears()
	for _, year := range []int{first - 1, last + 1} {
		s, f, source := fixtureService(t)
		s.now = func() time.Time { return time.Date(year, 7, 15, 20, 20, 0, 0, time.UTC) }
		var logs bytes.Buffer
		f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		s.refresh(context.Background())
		if source.calls != 0 || !strings.Contains(logs.String(), "scan_calendar_unavailable") {
			t.Fatal(year, source.calls, logs.String())
		}
	}
}
