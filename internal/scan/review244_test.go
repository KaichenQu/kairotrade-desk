package scan

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

func TestCommentVoiceRulesAndCompanyNames(t *testing.T) {
	reply := goodReply()
	reply["ticker"] = "XAIR"
	reply["catalyst"] = "Sonnet BioTherapeutics expanded an OpenAI agreement"
	reply["comment_zh"] = "财报前 2 天，观察成交量变化。"
	if got := validComment(reply, "XAIR", guardTestBand); got == nil || got.Catalyst != "" || got.Text != "财报前 2 天，观察成交量变化。" {
		t.Fatal(reply)
	}
	for _, text := range []string{"明早开盘直接买入，目标99.00", "价格 99.00", "价格 .50", "$ 20", "20 美元", "USD 20", "https://example.com", "www.example.com", "example.com/path"} {
		for _, field := range []string{"comment_zh", "risk_flags"} {
			r := goodReply()
			if field == "risk_flags" {
				r[field] = []any{text}
			} else {
				r[field] = text
			}
			got := validComment(r, "TTEK", guardTestBand)
			if field == "risk_flags" {
				if got == nil || len(got.RiskFlags) != 0 {
					t.Fatal(field, text, got)
				}
			} else if got != nil {
				t.Fatal(field, text)
			}
		}
	}
	for _, text := range []string{"下单", "挂单", "建仓", "加仓", "减仓", "清仓", "止损价", "目标价", "BUY now", "sell", "place an order"} {
		r := goodReply()
		r["comment_zh"] = text
		if validComment(r, "TTEK", guardTestBand) != nil {
			t.Fatal(text)
		}
	}

	reply = goodReply()
	reply["catalyst"] = "https://example.com"
	if validComment(reply, "TTEK", guardTestBand) != nil {
		t.Fatal("URL catalyst")
	}
	for _, field := range []string{"comment_zh", "risk_flags"} {
		f := newStoreFixture(t)
		s := New(f.app, nil, nil)
		c, _ := Evaluate(inputs(t)[0])
		r := goodReply()
		if field == "risk_flags" {
			r[field] = []any{"OpenAI says"}
		} else {
			r[field] = "DeepSeek 分析"
		}
		client := &fakeCommenter{reply: r}
		usage := TierUsage{}
		got := s.comment(context.Background(), "free", client, *c, nil, 0, 20, 1, 2, &usage)
		if (field == "comment_zh" && got != nil) || (field == "risk_flags" && (got == nil || len(got.RiskFlags) != 0)) || client.calls != 1 || f.reserveCalls != 1 {
			t.Fatal(field, got, client.calls, f.reserveCalls)
		}
	}
	f := newStoreFixture(t)
	s := New(f.app, nil, nil)
	c, _ := Evaluate(inputs(t)[0])
	r := goodReply()
	r["comment_zh"] = "明早开盘直接买入，目标99.00"
	client := &fakeCommenter{reply: r}
	usage := TierUsage{}
	if s.comment(context.Background(), "free", client, *c, []string{"明早开盘直接买入，目标99.00"}, 0, 20, 1, 2, &usage) != nil || client.calls != 2 {
		t.Fatal(client.calls)
	}
}

type tickerCommenter struct{ calls int }

func (c *tickerCommenter) CompleteJSONBounded(ctx context.Context, system string, messages []any, limit int) (map[string]any, llm.Usage, error) {
	c.calls++
	var data struct{ Candidate Candidate }
	raw := messages[0].(map[string]any)["content"].(string)
	json.Unmarshal([]byte(raw), &data)
	reply := goodReply()
	reply["ticker"] = data.Candidate.Ticker
	reply["catalyst"] = "OpenAI agreement"
	if data.Candidate.Ticker == "TTEK" {
		reply["comment_zh"] = "DeepSeek 分析"
	}
	return reply, llm.Usage{Valid: true, PromptTokens: 100, CompletionTokens: 20}, nil
}
func TestRejectedCommentKeepsMarketRowsAndTelegram(t *testing.T) {
	s, f, source := fixtureService(t)
	source.result.Candidates = append(source.result.Candidates, source.result.Candidates[0])
	source.result.Candidates[1].Ticker = "XAIR"
	source.result.Candidates[1].Name = "Sonnet BioTherapeutics"
	client := &tickerCommenter{}
	s.free = client
	called := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(body["text"].(string), "XAIR") {
			t.Error(body)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	s.telegramURL = server.URL
	f.app.Env["TELEGRAM_BOT_TOKEN"] = "fixture"
	f.app.Env["TELEGRAM_CHAT_ID"] = "fixture"
	day, _ := ParseDate("2026-11-11")
	run, err := s.Execute(context.Background(), day, "final")
	if err != nil || len(run.Rows) != 2 || run.Rows[0].Free != nil || run.Rows[1].Free == nil || client.calls != 2 || run.Free.Status != "partial" || called != 1 {
		t.Fatal(run, err, client.calls, called)
	}
	f.run = runRecord(run)
	w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
	var body struct {
		CommentModel *string `json:"commentModel"`
		Candidates   []struct {
			Ticker    string
			Name      string
			Comment   *string
			Quality   *string
			Catalyst  *string
			RiskFlags []string
		}
	}
	if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || len(body.Candidates) != 2 || body.Candidates[0].Comment != nil || body.Candidates[0].Quality != nil || body.Candidates[0].Catalyst != nil || body.Candidates[1].Ticker != "XAIR" || body.Candidates[1].Name != "Sonnet BioTherapeutics" || body.CommentModel == nil || *body.CommentModel != core.ModelKairoLow {
		t.Fatal(w.Code, w.Body.String(), err)
	}
}

func TestConfiguredCommentPrices(t *testing.T) {
	s, f, _ := fixtureService(t)
	s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 100, CompletionTokens: 50}}
	f.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = "3"
	f.app.Env["DEEPSEEK_OUTPUT_USD_PER_MTOK"] = "15"
	day, _ := ParseDate("2026-11-11")
	run, err := s.Execute(context.Background(), day, "final")
	if err != nil || run.Free.Cost != 0.00105 {
		t.Fatal(run.Free, err)
	}
	f.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = "0"
	f.app.Env["DEEPSEEK_OUTPUT_USD_PER_MTOK"] = "0"
	run, err = s.Execute(context.Background(), day, "final")
	if err != nil || run.Free.Cost != 0.00009 || run.Rows[0].Free == nil {
		t.Fatal(run, err)
	}
	for _, value := range []string{"bad", "NaN", "+Inf", "-1", "0"} {
		f.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = value
		before := f.reserveCalls
		run, err = s.Execute(context.Background(), day, "final")
		if err != nil || run.Rows[0].Free == nil || run.Free.Status != "complete" || run.Free.Cost != 0.00009 || f.reserveCalls != before+1 {
			t.Fatal(value, run, err)
		}
	}
}

func TestCatalystVendorNullsOnlyCatalystWithoutRetry(t *testing.T) {
	s, f, source := fixtureService(t)
	source.result.Candidates[0].Ticker = "XAIR"
	source.result.Candidates[0].Name = "Sonnet BioTherapeutics"
	reply := goodReply()
	reply["ticker"] = "XAIR"
	reply["catalyst"] = "Expanded OpenAI agreement"
	client := &fakeCommenter{reply: reply}
	s.free = client
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.Write([]byte(`{"ok":true}`)) }))
	defer server.Close()
	s.telegramURL = server.URL
	f.app.Env["TELEGRAM_BOT_TOKEN"] = "fixture"
	f.app.Env["TELEGRAM_CHAT_ID"] = "fixture"
	day, _ := ParseDate("2026-11-11")
	run, err := s.Execute(context.Background(), day, "final")
	if err != nil || client.calls != 1 || f.reserveCalls != 1 || calls != 1 || run.Free.Status != "complete" || run.Rows[0].Free == nil || run.Rows[0].Free.Catalyst != "" || run.Rows[0].Free.Text == "" || len(run.Rows[0].Free.RiskFlags) != 1 {
		t.Fatal(run, err, client.calls, calls)
	}
	stored := f.saved["candidates"].([]any)[0].(map[string]any)
	if stored["free_catalyst"] != nil || stored["free_comment_zh"] == nil || stored["free_quality"] == nil {
		t.Fatal(stored)
	}
	for _, plan := range []string{"basic", "pro"} {
		run.Rows[0].Free.Catalyst = "OpenAI legacy record"
		paid := *run.Rows[0].Free
		paid.Catalyst = "Anthropic legacy record"
		run.Rows[0].Paid = &paid
		f.run = runRecord(run)
		// Simulate existing database rows written before this filtering rule.
		record := f.run["scan_candidates"].([]any)[0].(map[string]any)
		record["free_catalyst"] = "OpenAI legacy record"
		record["paid_catalyst"] = "Anthropic legacy record"
		f.app.CurrentPlan = func(context.Context, string) (string, error) { return plan, nil }
		w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		row := body["candidates"].([]any)[0].(map[string]any)
		if row["catalyst"] != nil || row["comment"] == nil || row["quality"] == nil || len(row["riskFlags"].([]any)) != 1 || row["ticker"] != "XAIR" || row["name"] != "Sonnet BioTherapeutics" || body["commentModel"] == nil {
			t.Fatal(body)
		}
	}
}
