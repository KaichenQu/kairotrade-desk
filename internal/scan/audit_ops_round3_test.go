package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestFinnhubDecodeResetsUnattemptedClass(t *testing.T) {
	f := newStoreFixture(t)
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	calls := 0
	d := NewData(f.app, func(_ context.Context, _ string, _ url.Values, out any) error {
		calls++
		if calls == 1 {
			return finnhubFailure{attempted: false}
		}
		*out.(*json.RawMessage) = json.RawMessage(`{"unexpected":[]}`)
		return nil
	})
	d.sleep = func(context.Context, time.Duration) error { return nil }
	var out []any
	err := d.readFinnhub(context.Background(), "/stock/profile2", nil, &out)
	if !errors.Is(err, ErrUnavailable) || calls != 2 || strings.Count(logs.String(), "scan_data_failed") != 1 || !strings.Contains(logs.String(), "status=200 class=decode") || strings.Contains(logs.String(), "class=unavailable") {
		t.Fatal(calls, err, logs.String())
	}
}
