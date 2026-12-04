package scan

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

var guardTestBand = commentPriceBand{low: .0000001, high: .0000002}

func TestRound6ContextLeaks(t *testing.T) {
	for _, line := range []string{
		"目标价每股35美元", "分析师将目标价上调至每股45美元", "股价跌至每股28美元附近", "目標價每股35美元", "支撐位每股28美元",
		"Strong EPS could push the stock to $40", "Q3 EPS beat and analysts raised the price target to $45", "每股收益1.2美元 股价高于35美元", "EPS miss, to $28 next", "每股盈利超预期，低于28美元", "EPS beat could send shares from $28 to $35", "EPS beat with consensus at $40",
		"下方28支撑较强", "28支撑位", "回落至35周边企稳", "上方35天花板明显", "35只是短期压力", "35代表关键压力", "站上35台阶", "三十五支撑", "３５支撑", "回踩35起涨点", "35支持较强", "28周围", "35只有短期压力", "35位置关键", "35支撐", "35周圍", "35台階",
		"Upside to the mid-40s", "Support in the low 30s", "~35ish", "the 35-level", "回落至30s区间", "support-28 resistance-35", "Target 35-ish", "叁拾伍", "壓力位參拾伍", "看卅五", "目标廿八",
	} {
		assertRound4Text(t, line, true)
	}
}

func TestRound6FactualContexts(t *testing.T) {
	for _, line := range []string{"每股收益 1.25 美元", "EPS of $1.42 vs. $1.30", "EPS 1.25 美元，高于预期 1.10 美元", "每股收益 1.25 美元，高于预期的 1.10 美元", "3 支新药", "52 周新高", "2 代产品", "5 台设备", "5-year Boeing deal", "10-K", "5G", "1st", "2nd", "3rd", "4th", "Opened 120 new stores in 2026", "Cut 1,200 jobs, about 5% of its workforce", "3 additional workers", "3 more colors", "Sept 15"} {
		assertRound4Text(t, line, false)
	}
}

func TestRound6EmptyNormalizedText(t *testing.T) {
	for _, blank := range []string{"", "\u200b", "\u2060", "\u3164", "\u115f\u1160", "\uffa0", "\u2800"} {
		reply := goodReply()
		reply["comment_zh"] = blank
		if validComment(reply, "TTEK", guardTestBand) != nil {
			t.Errorf("blank comment accepted: %q", blank)
		}
		reply = goodReply()
		reply["catalyst"] = blank
		if got := validComment(reply, "TTEK", guardTestBand); got == nil || got.Catalyst != "" {
			t.Errorf("blank catalyst not cleared: %q %+v", blank, got)
		}
		if filteredCatalyst(blank, guardTestBand) != nil {
			t.Errorf("blank catalyst served: %q", blank)
		}
	}
}

func TestRound6EveryCollision(t *testing.T) {
	for _, word := range chineseUnitCollisions {
		assertRound4Text(t, "35"+word, true)
	}
	for _, line := range []string{"3 jobs", "3 job", "3 worker", "3 workers", "3 colors", "120 new stores", "120 additional stores", "120 more stores"} {
		assertRound4Text(t, line, false)
	}
	for _, line := range []string{"120 new more stores", "120 very new stores"} {
		assertRound4Text(t, line, true)
	}
}

func TestRound6UnitAuditInventory(t *testing.T) {
	raw, err := os.ReadFile("testdata/chinese_unit_audit.tsv")
	if err != nil {
		t.Fatal(err)
	}
	audited := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			audited[strings.Fields(line)[0]] = true
		}
	}
	for _, units := range [][]string{chineseTimeUnits, chineseCountUnits, chineseMagnitudes, chineseCurrencyUnits} {
		for _, unit := range units {
			if utf8.RuneCountInString(unit) == 1 && !audited[unit] {
				t.Errorf("single-character unit missing from audit: %s", unit)
			}
		}
	}
}
