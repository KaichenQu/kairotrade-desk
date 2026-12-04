package llm

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestUnknownTariffStopsBeforeModelReservation(t *testing.T) {
	client := fakeClient(func(*http.Request) (*http.Response, error) {
		t.Fatal("pricing preflight contacted model")
		return nil, nil
	})
	prepared, err := client.PrepareMessages([]any{map[string]any{"role": "user", "content": "question"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	at, _ := time.Parse(time.RFC3339, "2031-01-04T10:00:00+08:00")
	if maximum, err := PromptUpperBound("system", prepared, at); !errors.Is(err, ErrTariffCalendar) || maximum != 0 {
		t.Fatal("unsupported calendar accepted", maximum, err)
	}
}

func TestFlashPriceCalendarAndExactUnits(t *testing.T) {
	for _, tc := range []struct {
		date string
		want int64
	}{
		{"2026-10-20T09:00:00+08:00", 4206},
		{"2026-10-20T12:00:00+08:00", 2103},
		{"2026-10-20T14:00:00+08:00", 4206},
		{"2026-10-20T18:00:00+08:00", 2103},
		{"2026-10-05T10:00:00+08:00", 2103},
		{"2026-10-10T10:00:00+08:00", 2103},
		{"2027-01-04T10:00:00+08:00", 4206},
		{"2027-01-01T10:00:00+08:00", 2103},
		{"2027-02-05T10:00:00+08:00", 2103},
		{"2027-02-11T10:00:00+08:00", 2103},
		{"2027-02-12T10:00:00+08:00", 4206},
		{"2027-04-05T10:00:00+08:00", 2103},
		{"2027-05-05T10:00:00+08:00", 2103},
		{"2027-06-09T10:00:00+08:00", 2103},
		{"2027-09-15T10:00:00+08:00", 2103},
		{"2027-10-07T10:00:00+08:00", 2103},
	} {
		at, err := time.Parse(time.RFC3339, tc.date)
		if err != nil {
			t.Fatal(err)
		}
		got, err := FlashChargeUnits(Usage{Valid: true, PromptTokens: 11, CacheHitTokens: 1, CacheMissTokens: 10, CompletionTokens: 1, Created: at.Unix()})
		if err != nil || got != tc.want {
			t.Fatal(tc.date, got, err)
		}
	}
	at, _ := time.Parse(time.RFC3339, "2031-01-04T10:00:00+08:00")
	if _, err := FlashChargeUnits(Usage{Valid: true, PromptTokens: 1, CacheMissTokens: 1, CompletionTokens: 1, Created: at.Unix()}); !errors.Is(err, ErrTariffCalendar) {
		t.Fatal("unlisted holiday year accepted")
	}
}

func TestTariffCalendarHasFortyFiveDaysOfCoverage(t *testing.T) {
	if _, err := flashPeak(time.Now().AddDate(0, 0, 45)); err != nil {
		t.Fatal("extend the tariff calendar before it expires", err)
	}
}
