package scan

import (
	"context"
	"testing"
	"time"
)

func local(t *testing.T, date, clock string) time.Time {
	t.Helper()
	day, err := ParseDate(date)
	if err != nil {
		t.Fatal(err)
	}
	v, err := time.ParseInLocation("2006-01-02 15:04", date+" "+clock, day.Location())
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func TestSlotCalendar(t *testing.T) {
	for _, tc := range []struct{ date, clock, phase, at string }{{"2026-07-15", "15:40", "intraday", "15:40"}, {"2026-03-09", "16:20", "final", "16:20"}, {"2026-11-02", "16:20", "final", "16:20"}, {"2026-11-11", "15:39", "", ""}, {"2026-11-11", "15:40", "intraday", "15:40"}, {"2026-11-11", "16:19", "intraday", "15:40"}, {"2026-11-11", "16:20", "final", "16:20"}, {"2026-11-27", "12:40", "intraday", "12:40"}, {"2026-11-27", "13:20", "final", "13:20"}, {"2026-11-26", "16:20", "", ""}, {"2026-11-14", "16:20", "", ""}, {"2028-01-03", "16:20", "", ""}} {
		slots := DueSlots(local(t, tc.date, tc.clock))
		if tc.phase == "" {
			if len(slots) != 0 {
				t.Fatal(tc, slots)
			}
			continue
		}
		if len(slots) != 1 || slots[0].Phase != tc.phase || slots[0].At.Format("15:04") != tc.at || slots[0].Date != tc.date {
			t.Fatal(tc, slots)
		}
	}
	if _, err := ParseDate("2026-02-29"); err == nil {
		t.Fatal("invalid date")
	}
}
func TestScheduleDoneMarkersLeaseAndRestart(t *testing.T) {
	s, f, source := fixtureService(t)
	ctx := context.Background()
	s.refresh(ctx)
	s.refresh(ctx)
	if source.calls != 1 {
		t.Fatal("done marker", source.calls)
	}
	f.app.Cache.Delete(ctx, "public:scan:done:v1:2026-11-11:final")
	s.refresh(ctx)
	if source.calls != 1 {
		t.Fatal("persisted marker", source.calls)
	}
	f.app.Cache.Delete(ctx, "public:scan:done:v1:2026-11-11:final")
	f.exists = false
	// The new persistent retry gate also covers a lost cache/database done record.
	retryAt := s.now().Add(ScanRetryDelay)
	s.now = func() time.Time { return retryAt }
	token, _, _ := f.app.Cache.Acquire(ctx, "public:scan:execution:v1", time.Minute)
	s.refresh(ctx)
	if source.calls != 1 {
		t.Fatal("lease")
	}
	f.app.Cache.Release(ctx, "public:scan:execution:v1", token)
	source.err = ErrUnavailable
	s.refresh(ctx)
	if source.calls != 2 {
		t.Fatal(source.calls)
	}
	source.err = nil
	f.fail = true
	s.refresh(ctx)
	if source.calls != 2 {
		t.Fatal("missing schema")
	}
	f.fail = false
	f.app.Env["APCA_API_KEY_ID"] = ""
	s.refresh(ctx)
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	s.Run(cancelCtx)
	f.app.Env["APCA_API_KEY_ID"] = "fixture"
	s.source = &fakeSource{result: emptyResult()}
	s.now = func() time.Time { return local(t, "2026-11-26", "16:20") }
	cctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(cctx); close(done) }()
	stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}
