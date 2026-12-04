package scan

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestDottedCompaniesAndURLBoundaries(t *testing.T) {
	for _, company := range []string{"BigBear.ai 获得国防合同", "Amazon.com", "C3.ai", "JD.com"} {
		reply := goodReply()
		reply["catalyst"] = company
		if c := validComment(reply, "TTEK", guardTestBand); c == nil || c.Catalyst != company {
			t.Fatal(company, c)
		}
	}
	for _, url := range []string{"https://x.y", "www.x.y", "x.y/z"} {
		reply := goodReply()
		reply["catalyst"] = url
		if validComment(reply, "TTEK", guardTestBand) != nil {
			t.Fatal(url)
		}
	}
}
func TestNormalizedCommentChecksAndRiskNarratives(t *testing.T) {
	for _, text := range []string{"买\u200b入", "＄99", "￥９９", "９９.\u200b００", "开盘做多", "做空", "止盈", "Deep\u200bSeek 认为", "这是深度求索的观点", "使用克劳德分析"} {
		reply := goodReply()
		reply["comment_zh"] = text
		if validComment(reply, "TTEK", guardTestBand) != nil {
			t.Fatal(text)
		}
	}
	for _, text := range []string{"XAIR 放量突破", "AI 趋势仍需观察", "seller momentum", "orderly consolidation"} {
		reply := goodReply()
		reply["comment_zh"] = text
		if validComment(reply, "TTEK", guardTestBand) == nil {
			t.Fatal(text)
		}
	}
	for _, flag := range []struct{ id, label string }{{"insider_selling", "内部人卖出"}, {"institutional_selling", "机构减仓"}, {"profit_taking", "获利盘卖出压力"}} {
		reply := goodReply()
		reply["risk_flags"] = []any{flag.id}
		got := validComment(reply, "TTEK", guardTestBand)
		if got == nil || len(got.RiskFlags) != 1 || got.RiskFlags[0] != flag.label {
			t.Fatal(flag, got)
		}
	}
	for _, flag := range []string{"＄99", "99.00", "x.y/z", "Deep\u200bSeek"} {
		reply := goodReply()
		reply["risk_flags"] = []any{flag}
		got := validComment(reply, "TTEK", guardTestBand)
		if got == nil || len(got.RiskFlags) != 0 {
			t.Fatal(flag, got)
		}
	}
	if voiceNamesVendor("XAIR", []string{"AI"}) || !voiceNamesVendor("xAI", nil) || !voiceNamesVendor("使用深度求索分析", nil) {
		t.Fatal("vendor word boundaries")
	}
	if filteredCatalyst("Open\u200bAI agreement", guardTestBand) != nil {
		t.Fatal("stored catalyst bypass")
	}
	if got := normalizeCommentText("１\u200b２＄￥"); got != "12$$" {
		t.Fatal(got)
	}
}
func TestInvalidPricesFallbackAndLogNamesOnceAtStartup(t *testing.T) {
	f := newStoreFixture(t)
	f.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = "secret-invalid-rate"
	f.app.Env["DEEPSEEK_OUTPUT_USD_PER_MTOK"] = "0"
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s := New(f.app, nil, nil)
	if strings.Count(logs.String(), "DEEPSEEK_INPUT_USD_PER_MTOK") != 1 || strings.Count(logs.String(), "DEEPSEEK_OUTPUT_USD_PER_MTOK") != 1 || strings.Contains(logs.String(), "secret-invalid-rate") {
		t.Fatal(logs.String())
	}
	for i := 0; i < 3; i++ {
		in, out := s.freeCommentPrices()
		if in != FreeInputUSDPerMillion || out != FreeOutputUSDPerMillion {
			t.Fatal(in, out)
		}
	}
	if strings.Count(logs.String(), "scan_comment_pricing_unset") != 2 {
		t.Fatal(logs.String())
	}
	for _, value := range []string{"NaN", "+Inf", "-1", "0", " "} {
		f.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = value
		in, _ := s.freeCommentPrices()
		if in != FreeInputUSDPerMillion {
			t.Fatal(value, in)
		}
	}
	f.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = "3"
	in, out := s.freeCommentPrices()
	if in != 3 || out != FreeOutputUSDPerMillion {
		t.Fatal(in, out)
	}
}

func TestModelAliasesKeepWholeWordBoundaries(t *testing.T) {
	for _, name := range []string{"ChatGPT", "DeepSeekV3", "DeepSeekV3.2", "GPT4o", "Claude3", "Chat\u200bGPT"} {
		for _, field := range []string{"comment_zh", "risk_flags", "catalyst"} {
			reply := goodReply()
			if field == "risk_flags" {
				reply[field] = []any{name}
			} else {
				reply[field] = name + "认为形态良好"
			}
			got := validComment(reply, "TTEK", guardTestBand)
			if field == "catalyst" {
				if got == nil || got.Catalyst != "" {
					t.Fatal(name, field, got)
				}
			} else if field == "risk_flags" {
				if got == nil || len(got.RiskFlags) != 0 {
					t.Fatal(name, field, got)
				}
			} else if got != nil {
				t.Fatal(name, field, got)
			}
		}
		if !voiceNamesVendor(name, nil) || filteredCatalyst(name, guardTestBand) != nil {
			t.Fatal("stored alias", name)
		}
	}
	if voiceNamesVendor("XAIR 放量突破", []string{"AI"}) {
		t.Fatal("ticker boundary")
	}
}
