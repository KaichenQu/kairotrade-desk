package scan

import (
	"bytes"
	"context"
	"kairotrade/internal/llm"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var round2Flags = []struct{ id, label string }{
	{"volatility", "波动较大"}, {"earnings", "财报临近"}, {"gap_risk", "跳空风险"}, {"thin_liquidity", "流动性偏低"},
	{"high_short_interest", "空头占比较高"}, {"sector_weakness", "板块偏弱"}, {"extended_from_base", "偏离整理区"},
	{"insider_selling", "内部人卖出"}, {"institutional_selling", "机构减仓"}, {"profit_taking", "获利盘卖出压力"},
	{"wide_stop", "止损区间较宽"}, {"event_risk", "事件风险"}, {"dilution", "股本稀释风险"}, {"debt", "债务压力"},
	{"regulatory", "监管风险"}, {"uncertain_catalyst", "催化不明"},
}

func TestRiskFlagIDsMapToClosedLabels(t *testing.T) {
	for _, flag := range round2Flags {
		reply := goodReply()
		reply["risk_flags"] = []any{flag.id}
		got := validComment(reply, "TTEK", guardTestBand)
		if got == nil || len(got.RiskFlags) != 1 || got.RiskFlags[0] != flag.label {
			t.Fatal(flag, got)
		}
	}
	for _, flag := range []any{"unknown", "财报临近", "建议加仓", "止损 28", "Go long above 30", "https://example.com", "DeepSeek", nil, 1} {
		reply := goodReply()
		reply["risk_flags"] = []any{flag}
		if got := validComment(reply, "TTEK", guardTestBand); got == nil || len(got.RiskFlags) != 0 {
			t.Fatal(flag, got)
		}
	}
}
func TestSharedTextGuardReviewProbeTable(t *testing.T) {
	bad := []string{"公司业绩稳健可考虑分批买入", "公司业绩稳健建议机构买入", "target: 30", "支撑=-30", "support level 30", "target 30.5", "目标 30.5", "止损 28", "止损位 28", "stop loss 28", "take profit at 45", "entry 30, exit 45", "Go long above 30", "Short below 45", "accumulate under 30", "建议买进", "抄底", "逢低吸纳 30", "入场 30", "离场 45", "加 仓", "卖 出", "B uy at 30", "Buying at 30", "Purchase shares at 30", "Add to position at 30", "USD30", "30USD", "HKD3000", "30dollars", "30 dollars", "thirty dollars", "三十美元", "三十五元", "30块", "30 HKD", "JPY 3000", "30 euros", "﹩30", "止盈 45", "B\u200buy now", "bUy NOW", "buy-in at 30", "US$30", "＄30", "３０ 美元", "宜建仓", "应卖出", "可以进场", "马上清仓", "择机做空", "上看价 45", "support at 30", "resistance 45", "Price 30.5"}
	good := []string{"半导体板块需求回升", "元器件需求回升", "公司已买入股份", "机构持续减仓", "高管昨日卖出", "Revenue up 12%", "Opened 20 stores", "Q3 EPS beat by 8%", "营收增长 12%", "发布 3 款新品", "营收 120 亿元", "Guidance raised 5%", "Buyback program announced", "Insider selling disclosed", "内部人卖出", "机构减仓", "获利盘卖出压力", "Record order backlog", "Sell-side upgrade", "Buy-side upgrade", "Share buy-back approved", "Revenue USD1.2B", "Revenue 1.2BUSD", "Revenue $1.2B", "EPS 1.25 beat", "每股收益 1.25 超预期", "Revenue USD 1.2 billion", "增长 1.25%", "新增 1.5 万用户", "Opened 1.5 million stores"}
	for _, tt := range []struct {
		values []string
		unsafe bool
	}{{bad, true}, {good, false}} {
		for _, value := range tt.values {
			for _, field := range []string{"catalyst", "comment_zh"} {
				reply := goodReply()
				reply[field] = value
				got := validComment(reply, "TTEK", guardTestBand)
				if tt.unsafe {
					if field == "catalyst" {
						if got == nil || got.Catalyst != "" {
							t.Error(field, value, got)
						}
					} else if got != nil {
						t.Error(field, value, got)
					}
					if filteredCatalyst(value, guardTestBand) != nil {
						t.Error("stored catalyst", value)
					}
				} else if got == nil || (field == "catalyst" && got.Catalyst != value) || (field == "comment_zh" && got.Text != value) {
					t.Error("legitimate", field, value, got)
				}
			}
		}
	}
}
func TestStoredRiskFlagsOnlyServeCurrentLabels(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	run.Rows[0].Free.RiskFlags = []string{"建议加仓", "内部人卖出"}
	f.run = runRecord(run)
	w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
	if w.Code != 200 || strings.Contains(w.Body.String(), "建议加仓") || !strings.Contains(w.Body.String(), `"riskFlags":["内部人卖出"]`) {
		t.Fatal(w.Code, w.Body)
	}
}
func TestInvalidPendingCacheComputesNormally(t *testing.T) {
	for _, value := range []any{"not a snapshot", map[string]any{"run": map[string]any{"trade_date": "2026-11-10", "phase": "final"}}} {
		s, f, source := fixtureService(t)
		var logs bytes.Buffer
		f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		key := pendingRunKey("2026-11-11", "final")
		_ = f.app.Cache.SetShared(context.Background(), key, value, ScanMarkerTTL)
		day, _ := ParseDate("2026-11-11")
		_, err := s.Execute(context.Background(), day, "final")
		if err != nil || source.calls != 1 || f.saved == nil || !strings.Contains(logs.String(), "scan_pending_invalid") || strings.Contains(logs.String(), "not a snapshot") {
			t.Fatal(err, source.calls, logs.String())
		}
		if hit, _ := f.app.Cache.Get(context.Background(), key, nil); hit {
			t.Fatal("invalid entry remains")
		}
	}
}
func TestPendingCommentIsRevalidated(t *testing.T) {
	s, f, source := fixtureService(t)
	run := sampleRun(t)
	run.Rows[0].Free.Text = "立即买入 目标 45"
	run.Rows[0].Paid.RiskFlags = []string{"建议加仓"}
	_ = f.app.Cache.SetShared(context.Background(), pendingRunKey(run.TradeDate, run.Phase), snapshotRun(run, nil), ScanMarkerTTL)
	day, _ := ParseDate(run.TradeDate)
	_, err := s.Execute(context.Background(), day, run.Phase)
	if err != nil || source.calls != 0 {
		t.Fatal(err, source.calls)
	}
	row := f.saved["candidates"].([]any)[0].(map[string]any)
	if row["free_comment_zh"] != nil || len(row["paid_risk_flags"].([]any)) != 0 {
		t.Fatal(row)
	}
}
func TestSchedulerEqualGenerationPendingSendsNoTelegram(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	f.run = runRecord(run)
	f.exists = true
	_ = f.app.Cache.SetShared(context.Background(), pendingRunKey(run.TradeDate, run.Phase), snapshotRun(run, nil), ScanMarkerTTL)
	sends := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sends++; w.Write([]byte(`{"ok":true}`)) }))
	defer server.Close()
	s.telegramURL = server.URL
	f.app.Env["TELEGRAM_BOT_TOKEN"] = "fixture"
	f.app.Env["TELEGRAM_CHAT_ID"] = "fixture"
	day, _ := ParseDate(run.TradeDate)
	_, err := s.execute(context.Background(), day, run.Phase)
	if err != nil || sends != 0 {
		t.Fatal(err, sends)
	}
}
func TestValidReplyAtDeadlineIsRetained(t *testing.T) {
	s, f, _ := fixtureService(t)
	client := &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 10, CompletionTokens: 10}, call: func(ctx context.Context) { <-ctx.Done() }}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	usage := TierUsage{}
	got := s.comment(ctx, "free", client, *mustRound2Candidate(t), nil, 0, 20, 1, 2, &usage)
	if got == nil || f.reserveCalls != 1 || f.settleCalls != 1 {
		t.Fatal(got, f.reserveCalls, f.settleCalls)
	}
}

func mustRound2Candidate(t *testing.T) *Candidate {
	t.Helper()
	c, _ := Evaluate(inputs(t)[0])
	return c
}

func TestNormalizedURLChecksKeepDisplayText(t *testing.T) {
	for _, value := range []string{"https:\u200b//example.com", "ｈｔｔｐｓ：／／example.com"} {
		for _, field := range []string{"catalyst", "comment_zh"} {
			reply := goodReply()
			reply[field] = value
			if got := validComment(reply, "TTEK", guardTestBand); got != nil {
				t.Fatal(field, value, got)
			}
		}
	}
	reply := goodReply()
	if got := validComment(reply, "TTEK", guardTestBand); got == nil || got.Text != reply["comment_zh"] {
		t.Fatal("display punctuation changed", got)
	}
}
