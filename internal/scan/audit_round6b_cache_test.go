package scan

import (
	"context"
	"testing"
	"time"
)

func TestScanReadCacheV2IgnoresOldDecoderSnapshots(t *testing.T) {
	if scanDecodedCachePrefix != "public:scan:decoded:v2:" {
		t.Fatal(scanDecodedCachePrefix)
	}
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	f.run = runRecord(run)
	old := run
	old.Rows = append([]Row(nil), run.Rows...)
	old.Rows[0].Input.PreviousClose = 0
	old.Rows[0].Ticker = "OLD"
	ctx := context.Background()
	if err := f.app.Cache.SetShared(ctx, "public:scan:decoded:v1:", snapshotRun(old, []string{"1900-01-01"}), time.Minute); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.store.Load(ctx, "")
	if err != nil || got == nil || len(got.Rows) != 1 || got.Rows[0].Ticker != run.Rows[0].Ticker || got.Rows[0].Input.PreviousClose != run.Rows[0].Input.PreviousClose || f.calls != 2 {
		t.Fatal("old decoder snapshot served", got, err, f.calls)
	}
	var cached runSnapshot
	if hit, err := f.app.Cache.Get(ctx, scanDecodedCachePrefix, &cached); err != nil || !hit || len(cached.Inputs) != 1 || cached.Inputs[0].PreviousClose != run.Rows[0].Input.PreviousClose {
		t.Fatal("v2 snapshot missing previous close", cached, hit, err)
	}
}
