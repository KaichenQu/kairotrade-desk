package scan

import (
	"context"
	"encoding/json"
	"testing"

	"kairotrade/internal/llm"
)

func TestRound6PriceBandEveryPath(t *testing.T) {
	for _, field := range []string{"catalyst", "comment_zh"} {
		t.Run(field, func(t *testing.T) {
			s, f, _ := fixtureService(t)
			run := sampleRun(t)
			c := round6Candidate(35)
			run.Rows[0].Candidate = c
			reply := goodReply()
			reply[field] = "PT35"
			client := &fakeCommenter{reply: reply, usage: llm.Usage{Valid: true}}
			usage := TierUsage{}
			fresh := s.comment(context.Background(), "free", client, c, nil, 0, 20, 1, 2, &usage)
			if field == "catalyst" {
				if fresh == nil || fresh.Catalyst != "" {
					t.Fatal("fresh catalyst", fresh)
				}
			} else if fresh != nil {
				t.Fatal("fresh comment", fresh)
			}

			for _, tier := range []string{"free", "paid"} {
				comment := &Comment{Quality: "A", Catalyst: "known", Text: "等待触发"}
				if field == "catalyst" {
					comment.Catalyst = "PT35"
				} else {
					comment.Text = "PT35"
				}
				run.Rows[0].Free = comment
				run.Rows[0].Paid = comment
				record := candidateRecord(run.Rows[0], 1)
				if field == "catalyst" {
					if record[tier+"_catalyst"] != (*string)(nil) || record[tier+"_comment_zh"] == nil {
						t.Fatal("write catalyst", record)
					}
				} else if record[tier+"_comment_zh"] != nil {
					t.Fatal("write comment", record)
				}

				f.run = runRecord(sampleRun(t))
				stored := f.run["scan_candidates"].([]any)[0].(map[string]any)
				stored["previous_close"] = 35.
				stored["stop"] = 32.9
				stored["target1"] = 39.2
				// Inject a historical row after the write guard, with an unrelated current price.
				stored["price"] = 350.
				stored[tier+"_"+field] = "PT35"
				f.app.CurrentPlan = func(context.Context, string) (string, error) {
					if tier == "paid" {
						return "pro", nil
					}
					return "basic", nil
				}
				_ = f.app.Cache.Delete(context.Background(), scanDecodedCachePrefix)
				w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
				var body struct {
					Candidates []struct {
						Catalyst *string `json:"catalyst"`
						Comment  *string `json:"comment"`
					} `json:"candidates"`
				}
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Candidates) != 1 {
					t.Fatal(w.Code, w.Body)
				}
				got := body.Candidates[0]
				if field == "catalyst" {
					if got.Catalyst != nil || got.Comment == nil {
						t.Fatal("read catalyst", got)
					}
				} else if got.Comment != nil {
					t.Fatal("read comment", got)
				}
			}
			key := pendingRunKey(run.TradeDate, run.Phase)
			if err := f.app.Cache.SetShared(context.Background(), key, snapshotRun(run, nil), ScanMarkerTTL); err != nil {
				t.Fatal(err)
			}
			restored, hit, err := s.pendingRun(context.Background(), run.TradeDate, run.Phase)
			if err != nil || !hit {
				t.Fatal(err, hit)
			}
			for _, got := range []*Comment{restored.Rows[0].Free, restored.Rows[0].Paid} {
				if field == "catalyst" {
					if got == nil || got.Catalyst != "" {
						t.Fatal("pending catalyst", got)
					}
				} else if got != nil {
					t.Fatal("pending comment", got)
				}
			}
		})
	}
}

func TestRound6StoredPreviousClose(t *testing.T) {
	for _, price := range []any{nil, "35", 0, -1, 35., "absent"} {
		run := runRecord(sampleRun(t))
		record := run["scan_candidates"].([]any)[0].(map[string]any)
		if price == "absent" {
			delete(record, "previous_close")
		} else {
			record["previous_close"] = price
		}
		b, _ := json.Marshal(run)
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(b, &raw)
		got, err := decodeRun(raw)
		if price == "absent" {
			if err != nil || got.Rows[0].Input.PreviousClose != 0 {
				t.Fatal("absent price must retain the type zero value", got, err)
			}
		} else if price == 35. {
			if err != nil || got.Rows[0].Input.PreviousClose != 35 {
				t.Fatal(got, err)
			}
		} else if err != nil || got.Rows[0].Input.PreviousClose != 0 {
			t.Fatal("invalid previous close must disable model text, not deterministic data", got, err)
		}
	}
}
