package scan

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/llm"
)

func TestStoredScanWithoutCollectorKeys(t *testing.T) {
	s, f, _ := fixtureService(t)
	f.run = runRecord(sampleRun(t))
	for _, key := range []string{"APCA_API_KEY_ID", "APCA_API_SECRET_KEY", "FINNHUB_API_KEY", "DEEPSEEK_API_KEY", "ANTHROPIC_API_KEY"} {
		delete(f.app.Env, key)
	}
	if w := apiResponse(t, s, "/api/scan?lang=zh", "alice"); w.Code != 200 || !strings.Contains(w.Body.String(), `"entry":40.37`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := apiResponse(t, s, "/api/scan", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestScanPlanFailureUsesFreeComments(t *testing.T) {
	s, f, _ := fixtureService(t)
	f.run = runRecord(sampleRun(t))
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	f.app.CurrentPlan = func(context.Context, string) (string, error) { return "max", errors.New("private plan failure") }
	for range 2 {
		w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "等待触发") || strings.Contains(w.Body.String(), "波动仍需观察") {
			t.Fatal(w.Code, w.Body)
		}
	}
	if strings.Count(logs.String(), "scan_plan_unavailable") != 1 || strings.Contains(logs.String(), "private plan failure") {
		t.Fatal(logs.String())
	}
}

func TestScanSavesLevelsBeforeCommentDeadline(t *testing.T) {
	s, f, _ := fixtureService(t)
	// A blocked model must observe a durable run before its first token.
	client := &fakeCommenter{err: context.DeadlineExceeded, call: func(ctx context.Context) {
		if f.saved == nil || len(f.saved["candidates"].([]any)) != 1 {
			t.Error("levels were not saved before commentary")
		}
		<-ctx.Done()
	}}
	s.free = client
	s.commentTimeout = 15 * time.Millisecond
	// The model budget expires before the parent run budget.
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	day, _ := ParseDate("2026-11-11")
	run, err := s.Execute(ctx, day, "final")
	if err != nil || run.Free.Status != "partial" || ctx.Err() != nil {
		t.Fatal(run.Free, err, ctx.Err())
	}
	if f.saved == nil || !f.exists {
		t.Fatal("comment deadline discarded the deterministic run")
	}
}

func TestSavedSlotDoesNotReserveCommentsAgain(t *testing.T) {
	s, f, _ := fixtureService(t)
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}}
	s.refresh(context.Background())
	before := f.reserveCalls
	if before != 1 {
		t.Fatal(before)
	}
	s.refresh(context.Background())
	if f.reserveCalls != before {
		t.Fatal("completed rows charged twice", before, f.reserveCalls)
	}
}

func TestFailedCommentSaveRetriesWithoutAnotherReservation(t *testing.T) {
	s, f, _ := fixtureService(t)
	client := &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}, call: func(context.Context) { f.failSave = true }}
	s.free = client
	s.refresh(context.Background())
	if f.saved == nil || !f.exists || f.reserveCalls != 1 {
		t.Fatal(f.saved, f.reserveCalls)
	}
	f.failSave = false
	now := s.now().Add(ScanRetryDelay)
	s.now = func() time.Time { return now }
	s.refresh(context.Background())
	row := f.saved["candidates"].([]any)[0].(map[string]any)
	if row["free_comment_zh"] == nil || row["open"] != float64(38) || client.calls != 1 || f.reserveCalls != 1 {
		t.Fatal("saved commentary was not recovered", row, client.calls, f.reserveCalls)
	}
}

func TestLostCommentSaveResponseDoesNotAddUsageTwice(t *testing.T) {
	s, f, _ := fixtureService(t)
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}}
	transport := f.app.Client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	writes := 0
	f.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) {
		response, err := transport.RoundTrip(r)
		if r.URL.Path == "/rest/v1/rpc/replace_scan_run" {
			writes++
			if writes == 2 && err == nil {
				response.Body.Close()
				return nil, errors.New("fixture lost response")
			}
		}
		return response, err
	})
	s.refresh(context.Background())
	if writes != 2 || f.reserveCalls != 1 {
		t.Fatal(writes, f.reserveCalls)
	}
	now := s.now().Add(ScanRetryDelay)
	s.now = func() time.Time { return now }
	s.refresh(context.Background())
	if writes != 2 || f.reserveCalls != 1 {
		t.Fatal("committed generation saved twice", writes, f.reserveCalls)
	}
	if _, pending, err := s.pendingRun(context.Background(), "2026-11-11", "final"); err != nil || pending {
		t.Fatal(pending, err)
	}
}

func TestCommentCacheOutageStillSavesToDatabase(t *testing.T) {
	s, f, _ := fixtureService(t)
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}, call: func(context.Context) { _ = f.app.Cache.Close() }}
	day, _ := ParseDate("2026-11-11")
	run, err := s.Execute(context.Background(), day, "final")
	if err != nil || run.Free.Status != "complete" || f.saved["candidates"].([]any)[0].(map[string]any)["free_comment_zh"] == nil {
		t.Fatal(run.Free, err, f.saved)
	}
}

func TestEnrichmentGenerationUsesDatabaseTimestampPrecision(t *testing.T) {
	s, f, _ := fixtureService(t)
	now := s.now().Add(123456789 * time.Nanosecond)
	s.now = func() time.Time { return now }
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}}
	day, _ := ParseDate("2026-11-11")
	run, err := s.Execute(context.Background(), day, "final")
	if err != nil || run.GeneratedAt.Nanosecond()%1000 != 0 || !run.GeneratedAt.After(now.Truncate(time.Microsecond)) || f.saved["candidates"].([]any)[0].(map[string]any)["free_comment_zh"] == nil {
		t.Fatal(run.GeneratedAt, err)
	}
}

func TestPendingCommentSaveSurvivesPhaseRollover(t *testing.T) {
	s, f, _ := fixtureService(t)
	now := time.Date(2026, 11, 11, 20, 40, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}, call: func(context.Context) { f.failSave = true }}
	s.refresh(context.Background())
	now = now.Add(40 * time.Minute)
	f.failSave = false
	s.free = nil
	s.refresh(context.Background())
	if _, pending, err := s.pendingRun(context.Background(), "2026-11-11", "intraday"); err != nil || pending {
		t.Fatal(pending, err)
	}
	if f.reserveCalls != 1 {
		t.Fatal("phase rollover regenerated commentary", f.reserveCalls)
	}
}

func TestPendingCommentSaveDoesNotOverwriteNewerRun(t *testing.T) {
	s, f, _ := fixtureService(t)
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}, call: func(context.Context) { f.failSave = true }}
	s.refresh(context.Background())
	f.failSave = false
	newer := sampleRun(t)
	newer.Rows[0].Entry = 123.45
	if err := s.store.Save(context.Background(), newer); err != nil {
		t.Fatal(err)
	}
	now := s.now().Add(ScanRetryDelay)
	s.now = func() time.Time { return now }
	s.free = nil
	s.refresh(context.Background())
	if entry := f.saved["candidates"].([]any)[0].(map[string]any)["entry"]; entry != 123.45 {
		t.Fatal("stale queue overwrote a newer run", entry)
	}
}
