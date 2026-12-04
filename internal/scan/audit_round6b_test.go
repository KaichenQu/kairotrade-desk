package scan

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func TestCapitalNumeralsRequireRun(t *testing.T) {
	for _, line := range []string{"公司参与回购计划", "大陆需求回暖", "新产品陆续交付", "拾级而上", "壹", "贰", "叁", "肆", "伍", "陆", "柒", "捌", "玖", "拾", "佰", "仟", "參", "伍-陆"} {
		assertRound6Text(t, line, round6Candidate(35), false)
	}
	for _, line := range []string{"叁拾伍", "看叁拾伍", "參拾伍", "伍陆", "看壹佰"} {
		assertRound6Text(t, line, round6Candidate(35), true)
	}
}

func TestMissingPriceBandDropsModelText(t *testing.T) {
	for _, price := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		c := round6Candidate(35)
		c.Input.PreviousClose = price
		band := commentPrices(c)
		if checkedComment(&Comment{Quality: "A", Catalyst: "known", Text: "等待触发"}, band) != nil || filteredCatalyst("known", band) != nil {
			t.Fatal("unpriced model text accepted", price)
		}
	}
	for _, price := range []any{"absent", nil, "35", 0, -1} {
		for _, tier := range []string{"free", "paid"} {
			s, f, _ := fixtureService(t)
			f.run = runRecord(sampleRun(t))
			record := f.run["scan_candidates"].([]any)[0].(map[string]any)
			if price == "absent" {
				delete(record, "previous_close")
			} else {
				record["previous_close"] = price
			}
			f.app.CurrentPlan = func(context.Context, string) (string, error) {
				if tier == "paid" {
					return "pro", nil
				}
				return "basic", nil
			}
			response := apiResponse(t, s, "/api/scan", "alice")
			var body struct {
				Candidates []struct {
					Ticker   string  `json:"ticker"`
					Price    float64 `json:"price"`
					Stop     float64 `json:"stop"`
					Target   float64 `json:"target1"`
					Catalyst *string `json:"catalyst"`
					Comment  *string `json:"comment"`
				} `json:"candidates"`
			}
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &body) != nil || len(body.Candidates) != 1 {
				t.Fatal(response.Code, response.Body)
			}
			got := body.Candidates[0]
			if got.Catalyst != nil || got.Comment != nil || got.Ticker != record["ticker"] || got.Price != record["price"] || got.Stop != record["stop"] || got.Target != record["target1"] {
				t.Fatal("stored row", got, record)
			}
		}
	}
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	run.Rows[0].Input.PreviousClose = 0
	before := run.Rows[0].Candidate
	snapshot := snapshotRun(run, nil)
	if err := f.app.Cache.SetShared(context.Background(), pendingRunKey(run.TradeDate, run.Phase), snapshot, ScanMarkerTTL); err != nil {
		t.Fatal(err)
	}
	restored, hit, err := s.pendingRun(context.Background(), run.TradeDate, run.Phase)
	if err != nil || !hit || len(restored.Rows) != 1 {
		t.Fatal(restored, hit, err)
	}
	got := restored.Rows[0]
	if got.Free != nil || got.Paid != nil || !reflect.DeepEqual(got.Candidate, before) {
		t.Fatal("cached snapshot", got)
	}
}
