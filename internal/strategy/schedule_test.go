package strategy

import (
	"bytes"
	"context"
	"errors"
	"kairotrade/internal/scan"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestScheduleCalendar(t *testing.T) {
	for _, tc := range []struct{ date, clock, want, offset string }{
		{"2026-11-11", "10:16", "", ""}, {"2026-11-11", "10:17", "10:17", "-0500"},
		{"2026-11-11", "10:47", "10:47", "-0500"}, {"2026-11-11", "16:17", "16:17", "-0500"},
		{"2026-11-27", "12:47", "12:47", "-0500"}, {"2026-11-27", "13:17", "13:17", "-0500"}, {"2026-11-27", "16:17", "13:17", "-0500"},
		{"2026-11-26", "16:17", "", ""}, {"2026-11-14", "16:17", "", ""},
		{"2026-03-06", "10:17", "10:17", "-0500"}, {"2026-03-08", "10:17", "", ""}, {"2026-03-09", "10:17", "10:17", "-0400"},
		{"2026-10-30", "10:17", "10:17", "-0400"}, {"2026-11-01", "10:17", "", ""}, {"2026-11-02", "10:17", "10:17", "-0500"},
	} {
		t.Run(tc.date+" "+tc.clock, func(t *testing.T) {
			slot, ok := DueSlot(ny(t, tc.date, tc.clock))
			if ok != (tc.want != "") || (ok && (slot.Format("15:04") != tc.want || slot.Format("-0700") != tc.offset)) {
				t.Fatal(slot, ok)
			}
		})
	}
	for _, tc := range []struct {
		date, clock string
		want        bool
	}{{"2026-11-11", "09:29", false}, {"2026-11-11", "09:31", true}, {"2026-11-11", "19:00", true}, {"2026-11-26", "19:00", false}} {
		_, ok := startupDue(ny(t, tc.date, tc.clock))
		if ok != tc.want {
			t.Fatal(tc)
		}
	}
}
func TestSchedulerLeaseAndDurableRuns(t *testing.T) {
	s, store, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	s.refresh(context.Background(), false)
	s.refresh(context.Background(), false)
	if source.calls != 1 {
		t.Fatal("duplicate run", source.calls)
	}
	// A restart consults persisted last_run_at inside the shared execution lease.
	s.refresh(context.Background(), true)
	if source.calls != 1 {
		t.Fatal("restart", source.calls)
	}
	now := s.now().Add(31 * time.Minute)
	s.now = func() time.Time { return now }
	s.refresh(context.Background(), false)
	if source.calls != 1 {
		t.Fatal("past close")
	}
	s.refresh(context.Background(), true)
	if source.calls != 2 {
		t.Fatal("startup catchup")
	}
	store.rows[0].LastRunAt = nil
	token, ok, err := s.app.Cache.Acquire(context.Background(), "public:strategies:execution:v1", time.Minute)
	if err != nil || !ok {
		t.Fatal(err)
	}
	s.refresh(context.Background(), true)
	if source.calls != 2 {
		t.Fatal("overlap")
	}
	_ = s.app.Cache.Release(context.Background(), "public:strategies:execution:v1", token)
	source.err = ErrUnavailable
	s.refresh(context.Background(), true)
	if store.saves != 2 {
		t.Fatal("outage saved")
	}
	calls, saves := source.calls, store.saves
	store.fail = true
	s.refresh(context.Background(), true)
	if source.calls != calls || store.saves != saves {
		t.Fatal("failed store performed work")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Run(ctx)
	if source.calls != calls || store.saves != saves {
		t.Fatal("canceled worker performed work")
	}
	s.app.Env["APCA_API_KEY_ID"] = ""
	s.refresh(context.Background(), false)
	s.Run(context.Background())
	if source.calls != calls || store.saves != saves {
		t.Fatal("unconfigured worker performed work")
	}

}
func TestWorkerSeedAndCancel(t *testing.T) {
	s, store, _ := serviceFixture(t)
	store.rows[0].Visibility = "private"
	ctx, cancel := context.WithCancel(context.Background())
	s.candidates = func(context.Context) ([]string, error) { cancel(); return nil, context.Canceled }
	s.Run(ctx)
	if store.seeds != 1 || store.rows[0].Visibility != "private" {
		t.Fatal("seed changed visibility")
	}
}

func TestSchedulerRetryBudget(t *testing.T) {
	s, store, source := serviceFixture(t)
	source.err = ErrUnavailable
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	now := ny(t, "2026-11-11", "16:17")
	s.now = func() time.Time { return now }
	for i := 0; i < scan.ScanMaxAttempts+2; i++ {
		s.refresh(context.Background(), false)
		calls := source.calls
		s.refresh(context.Background(), false)
		if source.calls != calls {
			t.Fatal("retry delay ignored")
		}
		now = now.Add(scan.ScanRetryDelay)
	}
	if source.calls != scan.ScanMaxAttempts || store.saves != 0 || !strings.Contains(logs.String(), "class=unavailable") {
		t.Fatal(source.calls, store.saves, logs.String())
	}
	fresh, _, untouched := serviceFixture(t)
	fresh.now = func() time.Time { return ny(t, "2026-11-11", "18:00") }
	fresh.refresh(context.Background(), false)
	if untouched.calls != 0 {
		t.Fatal("late poll started a new slot")
	}
	if failureClass("run", context.Canceled) != "deadline" || failureClass("store", errors.New("bad")) != "store" {
		t.Fatal("error class")
	}
}
