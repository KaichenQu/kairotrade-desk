package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

type fakeSource struct {
	result           Result
	err              error
	newsErr          error
	calls, newsCalls int
	compute          func(context.Context) error
}

func (f *fakeSource) Compute(ctx context.Context, _ time.Time) (Result, error) {
	f.calls++
	if f.compute != nil {
		return f.result, f.compute(ctx)
	}
	return f.result, f.err
}
func (f *fakeSource) Headlines(context.Context, string, time.Time) ([]string, error) {
	f.newsCalls++
	return []string{"headline"}, f.newsErr
}
func fixtureService(t *testing.T) (*Service, *storeFixture, *fakeSource) {
	f := newStoreFixture(t)
	r := emptyResult()
	r.Feed = "delayed_sip"
	r.add(inputs(t)[0])
	r.Coverage = Coverage{40, 4960}
	source := &fakeSource{result: r}
	s := New(f.app, source, nil)
	s.now = func() time.Time { return time.Date(2026, 11, 11, 21, 20, 0, 0, time.UTC) }
	return s, f, source
}
func apiResponse(t *testing.T, s *Service, path, uid string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	r := httptest.NewRequest("GET", path, nil)
	r = r.WithContext(core.WithUser(r.Context(), core.User{ID: uid}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
func TestAPIPlanSelectionAndPublicNames(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	for _, tc := range []struct {
		plan       string
		free, paid bool
		want       any
		model      any
	}{{"basic", true, true, "等待触发", core.ModelKairoLow}, {"free", true, true, "等待触发", core.ModelKairoLow}, {"pro", true, true, "波动仍需观察", core.ModelKairoHigh}, {"max", true, true, "波动仍需观察", core.ModelKairoHigh}, {"basic", false, true, nil, nil}, {"pro", true, false, "等待触发", core.ModelKairoLow}, {"basic", false, false, nil, nil}} {
		t.Run(fmt.Sprintf("%s/free=%t/paid=%t", tc.plan, tc.free, tc.paid), func(t *testing.T) {
			r := run
			if !tc.free {
				r.Rows = append([]Row(nil), run.Rows...)
				r.Rows[0].Free = nil
			}
			if !tc.paid {
				r.Rows = append([]Row(nil), r.Rows...)
				r.Rows[0].Paid = nil
				r.Paid.Status = "partial"
			}
			f.run = runRecord(r)
			_ = f.app.Cache.Delete(context.Background(), scanDecodedCachePrefix)
			f.app.CurrentPlan = func(context.Context, string) (string, error) { return tc.plan, nil }
			w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal(w.Header())
			}
			var body map[string]any
			if json.Unmarshal(w.Body.Bytes(), &body) != nil {
				t.Fatal(w.Body)
			}
			row := body["candidates"].([]any)[0].(map[string]any)
			if row["comment"] != tc.want || body["commentModel"] != tc.model || body["phase"] != "final" || row["entry"] != 40.37 {
				t.Fatal(body)
			}
			if tc.plan == "basic" && strings.Contains(w.Body.String(), "paid catalyst") {
				t.Fatal("paid leak to Basic")
			}
			for _, output := range []string{w.Body.String(), FormatTelegram(r, core.English)} {
				if privateModelName.MatchString(output) {
					t.Fatal("private model in public output", output)
				}
			}
		})
	}
	f.app.CurrentPlan = nil
	f.run = runRecord(run)
	if w := apiResponse(t, s, "/api/scan?date=2026-11-11", "alice"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// This test pins every forbidden spelling, independent of the production filter.
	output := apiResponse(t, s, "/api/scan", "alice").Body.String() + FormatTelegram(run, core.English)
	for _, name := range []string{"deepseek", "grok", "xai", "claude", "anthropic", "openai", "gpt", "haiku", "sonnet", "opus"} {
		if strings.Contains(strings.ToLower(output), name) {
			t.Fatal(name)
		}
	}
}
func TestAPIUnavailableAuthenticationAndDate(t *testing.T) {
	s, f, _ := fixtureService(t)
	if w := apiResponse(t, s, "/api/scan", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, date := range []string{"bad", "2026-02-30", "2026-1-1"} {
		if w := apiResponse(t, s, "/api/scan?date="+date, "alice"); w.Code != 400 {
			t.Fatal(date, w.Code)
		}
	}
	if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 503 {
		t.Fatal(w.Code)
	}
	f.fail = true
	if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 503 || !strings.Contains(w.Body.String(), "unavailable") {
		t.Fatal(w.Code, w.Body)
	}
	f.fail = false
	f.run = runRecord(sampleRun(t))
	f.app.CurrentPlan = func(context.Context, string) (string, error) { return "", errors.New("offline") }
	if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	f.app.CurrentPlan = nil
	f.run["name"] = "unused"
	r := sampleRun(t)
	r.Rows[0].Free.Text = "DeepSeek"
	f.run = runRecord(r)
	if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 200 || strings.Contains(w.Body.String(), "DeepSeek") {
		t.Fatal(w.Code, w.Body)
	}
	f.app.Env["APCA_API_KEY_ID"] = ""
	if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 200 {
		t.Fatal(w.Code)
	}
}
func TestExecuteCommentsBudgetAndFailures(t *testing.T) {
	s, f, source := fixtureService(t)
	day, _ := ParseDate("2026-11-11")
	s.free = &fakeCommenter{usage: llm.Usage{Valid: true, PromptTokens: 100, CompletionTokens: 50}, reply: goodReply()}
	s.paid = &fakeCommenter{usage: llm.Usage{Valid: true, PromptTokens: 100, CompletionTokens: 50}, reply: goodReply()}
	run, err := s.Execute(context.Background(), day, "final")
	if err != nil || len(run.Rows) != 1 || run.Rows[0].Free == nil || run.Rows[0].Paid == nil || source.newsCalls != 1 || f.saved == nil || run.Coverage.MarketCapSkipped != 4960 {
		t.Fatal(run, err)
	}
	f.freeCost = 20
	f.paidCost = 20
	run, err = s.Execute(context.Background(), day, "intraday")
	if err != nil || run.Rows[0].Free != nil || run.Rows[0].Paid != nil || run.Free.Status != "budget_exceeded" || run.Paid.Status != "budget_exceeded" {
		t.Fatal(run, err)
	}
	s.free = nil
	s.paid = nil
	run, err = s.Execute(context.Background(), day, "final")
	if err != nil || run.Free.Status != "unconfigured" || run.Paid.Status != "unconfigured" {
		t.Fatal(run, err)
	}
	f.freeCost = 0
	s.free = &fakeCommenter{failures: 2, reply: goodReply()}
	source.newsErr = ErrUnavailable
	run, err = s.Execute(context.Background(), day, "final")
	if err != nil || run.Rows[0].Free != nil || run.Free.Status != "partial" {
		t.Fatal(run, err)
	}
	source.err = ErrUnavailable
	if _, err = s.Execute(context.Background(), day, "final"); err == nil {
		t.Fatal("source error")
	}
	source.err = nil
	f.fail = true
	before := source.calls
	if _, err = s.Execute(context.Background(), day, "final"); err == nil || source.calls != before {
		t.Fatal("schema probe")
	}
	f.fail = false
	if _, err = s.Execute(context.Background(), day, "wrong"); err == nil {
		t.Fatal("invalid phase")
	}
	token, _, _ := f.app.Cache.Acquire(context.Background(), "public:scan:execution:v1", time.Minute)
	if _, err = s.Execute(context.Background(), day, "final"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	f.app.Cache.Release(context.Background(), "public:scan:execution:v1", token)
	f.app.Env["FINNHUB_API_KEY"] = ""
	if _, err = s.Execute(context.Background(), day, "final"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestSourceFailurePublishesNothing(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprint(timeout), func(t *testing.T) {
			s, f, source := fixtureService(t)
			comments := &fakeCommenter{reply: goodReply()}
			s.free = comments
			s.paid = comments
			telegramCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { telegramCalls++; w.WriteHeader(200) }))
			defer server.Close()
			s.telegramURL = server.URL
			f.app.Env["TELEGRAM_BOT_TOKEN"] = "fixture"
			f.app.Env["TELEGRAM_CHAT_ID"] = "fixture"
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			want := ErrUnavailable
			if timeout {
				want = context.DeadlineExceeded
				source.compute = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
			} else {
				source.err = want
			}
			day, _ := ParseDate("2026-11-11")
			run, err := s.Execute(ctx, day, "final")
			if !errors.Is(err, want) || len(run.Rows) != 0 || f.saved != nil || f.exists || comments.calls != 0 || source.newsCalls != 0 || telegramCalls != 0 {
				t.Fatal(run, err, f.saved, comments.calls, source.newsCalls, telegramCalls)
			}
		})
	}
}

func TestScanContractDatesAndArrays(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	intraday := run
	intraday.Phase = "intraday"
	earlier := run
	earlier.TradeDate = "2026-11-09"
	f.history = []Run{intraday, run, earlier}
	for _, tc := range []struct{ query, want, phase string }{{"", "2026-11-11", "final"}, {"2026-11-12", "2026-11-11", "final"}, {"2026-11-10", "2026-11-09", "final"}, {"2026-11-11", "2026-11-11", "final"}} {
		w := apiResponse(t, s, "/api/scan?date="+tc.query, "alice")
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != 200 || body["date"] != tc.want || body["phase"] != tc.phase {
			t.Fatal(w.Code, w.Body.String())
		}
		dates := body["dates"].([]any)
		found := false
		for i, date := range dates {
			found = found || date == tc.want
			if i > 0 && dates[i-1].(string) < date.(string) {
				t.Fatal(dates)
			}
		}
		if !found || body["excludedCounts"].(map[string]any)["locked"] != float64(100) || body["coverage"].(map[string]any)["marketCapSkipped"] != float64(4960) {
			t.Fatal(body)
		}
	}
	for _, date := range []string{"bad", "2026-02-30", "2026-1-1"} {
		w := apiResponse(t, s, "/api/scan?lang=zh&date="+date, "alice")
		if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"code":"invalid_date","error":"日期无效。"}` {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := apiResponse(t, s, "/api/scan?date=2020-01-01", "alice"); w.Code != 503 || !strings.Contains(w.Body.String(), `"status":"unavailable"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	// The served date remains in the navigation window even beyond the latest thirty dates.
	f.history = []Run{}
	for i := 0; i < 40; i++ {
		r := run
		r.TradeDate = time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -i).Format("2006-01-02")
		f.history = append(f.history, r)
	}
	got, dates, err := s.store.Load(context.Background(), f.history[39].TradeDate)
	if err != nil || got == nil || len(dates) != 30 || dates[29] != got.TradeDate {
		t.Fatal(got, dates, err)
	}
	f.history = []Run{{TradeDate: run.TradeDate, Phase: "final", GeneratedAt: run.GeneratedAt}}
	_ = f.app.Cache.Delete(context.Background(), scanDecodedCachePrefix)
	w := apiResponse(t, s, "/api/scan", "alice")
	for _, field := range []string{"candidates", "excluded", "dates"} {
		if strings.Contains(w.Body.String(), `"`+field+`":null`) {
			t.Fatal(w.Body.String())
		}
	}
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"candidates":[]`) || !strings.Contains(w.Body.String(), `"excluded":[]`) {
		t.Fatal(w.Code, w.Body.String())
	}
	run.Rows[0].Sources = nil
	run.Rows[0].Flags = nil
	run.Rows[0].Free.RiskFlags = nil
	f.history = []Run{run}
	_ = f.app.Cache.Delete(context.Background(), scanDecodedCachePrefix)
	w = apiResponse(t, s, "/api/scan", "alice")
	for _, field := range []string{"sources", "flags", "riskFlags"} {
		if !strings.Contains(w.Body.String(), `"`+field+`":[]`) {
			t.Fatal(w.Body.String())
		}
	}
	f.history = []Run{}
	_ = f.app.Cache.Delete(context.Background(), scanDecodedCachePrefix)
	w = apiResponse(t, s, "/api/scan", "alice")
	if w.Code != 503 || !strings.Contains(w.Body.String(), `"dates":[]`) {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestScanContractOnlyCommentsVaryByPlan(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	run.Rows[0].Sources = []string{"momentum", "sma_reclaim"}
	run.Rows[0].Flags = []string{"earnings", "wide_stop", "minute_aggregate"}
	f.run = runRecord(run)
	var baseline string
	for _, plan := range []string{"basic", "pro", "max"} {
		f.app.CurrentPlan = func(context.Context, string) (string, error) { return plan, nil }
		w := apiResponse(t, s, "/api/scan", "alice")
		var body map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if body["optionsFlow"].(map[string]any)["reason"] != OptionsFlowReason {
			t.Fatal(body)
		}
		row := body["candidates"].([]any)[0].(map[string]any)
		for _, key := range []string{"sources", "flags"} {
			expected := run.Rows[0].Sources
			if key == "flags" {
				expected = run.Rows[0].Flags
			}
			raw, _ := json.Marshal(expected)
			got, _ := json.Marshal(row[key])
			if string(raw) != string(got) {
				t.Fatal(row)
			}
		}
		delete(body, "commentModel")
		for _, key := range []string{"quality", "catalyst", "riskFlags", "comment"} {
			delete(row, key)
		}
		raw, _ := json.Marshal(body)
		if baseline == "" {
			baseline = string(raw)
		} else if string(raw) != baseline {
			t.Fatal(plan, string(raw), baseline)
		}
	}
}

func TestCommentChargesSurviveCanceledAndUnsavedRuns(t *testing.T) {
	for _, kind := range []string{"cancel", "save_failure"} {
		t.Run(kind, func(t *testing.T) {
			s, f, _ := fixtureService(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			client := &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 100, CompletionTokens: 50}}
			client.call = func(context.Context) {
				if len(f.charges) != 1 {
					t.Error("model called before durable reservation")
				}
				if kind == "cancel" {
					cancel()
				} else {
					f.failSave = true
				}
			}
			s.free = client
			day, _ := ParseDate("2026-11-11")
			run, err := s.Execute(ctx, day, "final")
			if (err != nil) != (kind == "save_failure") || len(run.Rows) != 1 || f.saved == nil || f.freeCost <= 0 || f.settleCalls != 1 {
				t.Fatal(run, err, f.saved, f.freeCost, f.settleCalls)
			}
			if kind == "cancel" && (run.Free.Status != "complete" || run.Rows[0].Free == nil) {
				t.Fatal(run.Free)
			}
			// An exhausted durable budget remains exhausted even without a saved run.
			f.freeCost = 20
			f.failSave = false
			client.call = nil
			before := client.calls
			if _, err := s.Execute(context.Background(), day, "final"); err != nil || client.calls != before {
				t.Fatal(err, client.calls, before)
			}
		})
	}
}
