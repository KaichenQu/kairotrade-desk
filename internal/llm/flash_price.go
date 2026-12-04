package llm

import (
	"encoding/json"
	"errors"
	"time"
)

const MeteredOutputLimit = 4096
const UnitsPerYuan int64 = 100_000_000
const UnitsPerPip int64 = 10_000_000

var beijing = func() *time.Location {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	return location
}()

// ErrTariffCalendar means pricing is unavailable for the requested calendar year.
var ErrTariffCalendar = errors.New("DeepSeek tariff calendar unavailable")

var chinaHolidays = map[int]map[string]bool{
	// State Council's 2026 holiday notice, 国办发明电〔2025〕7号.
	2026: {
		"2026-01-01": true, "2026-01-02": true,
		"2026-02-16": true, "2026-02-17": true, "2026-02-18": true,
		"2026-02-19": true, "2026-02-20": true, "2026-02-23": true,
		"2026-04-06": true,
		"2026-05-01": true, "2026-05-04": true, "2026-05-05": true,
		"2026-06-19": true, "2026-09-25": true,
		"2026-10-01": true, "2026-10-02": true, "2026-10-05": true,
		"2026-10-06": true, "2026-10-07": true,
	},
	// shortcut: statutory holiday blocks without 调休 swap days; replace with the State Council notice when published (usually November).
	// Lunar dates: https://data.weather.gov.hk/weatherAPI/hko_data/calendar/nongli_calendar_2027.csv
	2027: {
		"2027-01-01": true,
		"2027-02-05": true, "2027-02-06": true, "2027-02-07": true,
		"2027-02-08": true, "2027-02-09": true, "2027-02-10": true, "2027-02-11": true,
		"2027-04-05": true,
		"2027-05-01": true, "2027-05-02": true, "2027-05-03": true,
		"2027-05-04": true, "2027-05-05": true,
		"2027-06-09": true, "2027-09-15": true,
		"2027-10-01": true, "2027-10-02": true, "2027-10-03": true,
		"2027-10-04": true, "2027-10-05": true, "2027-10-06": true, "2027-10-07": true,
	},
}

func flashPeak(at time.Time) (bool, error) {
	local := at.In(beijing)
	holidays, ok := chinaHolidays[local.Year()]
	if !ok {
		return false, ErrTariffCalendar
	}
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday || holidays[local.Format("2006-01-02")] {
		return false, nil
	}
	hour := local.Hour()
	return (hour >= 9 && hour < 12) || (hour >= 14 && hour < 18), nil
}

// FlashChargeUnits applies the official per-token CNY Flash prices and the
// product's 1.5 multiplier, exactly in units of 10^-8 yuan.
func FlashChargeUnits(usage Usage) (int64, error) {
	if !usage.Valid || usage.PromptTokens < 1 || usage.CompletionTokens < 1 ||
		usage.CacheHitTokens < 0 || usage.CacheMissTokens < 0 ||
		usage.CacheHitTokens+usage.CacheMissTokens != usage.PromptTokens {
		return 0, errors.New("invalid DeepSeek usage")
	}
	peak, err := flashPeak(time.Unix(usage.Created, 0))
	if err != nil {
		return 0, err
	}
	hit, miss, output := int64(3), int64(150), int64(600)
	if peak {
		hit, miss, output = 6, 300, 1200
	}
	return int64(usage.CacheHitTokens)*hit + int64(usage.CacheMissTokens)*miss + int64(usage.CompletionTokens)*output, nil
}

// PromptUpperBound uses the UTF-8 byte count as a conservative token ceiling.
// Each provider token encodes at least one byte; all generated output is capped.
func PromptUpperBound(system any, prepared *PreparedMessages, at time.Time) (int64, error) {
	if prepared == nil || !officialFlash(prepared.base, prepared.model) {
		return 0, errors.New("metered billing requires official DeepSeek Flash")
	}
	if _, err := flashPeak(at); err != nil {
		return 0, err
	}
	b, err := json.Marshal(messagesForOpenAI(system, prepared.messages))
	if err != nil {
		return 0, err
	}
	// 1024 bytes cover provider-added framing and metadata beyond the payload.
	return (int64(len(b))+1024)*300 + int64(MeteredOutputLimit)*1200, nil
}
