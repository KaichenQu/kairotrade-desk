package llm

import (
	"reflect"
	"testing"
)

func TestPaidCommentSchemaEnumeratesRiskIDs(t *testing.T) {
	properties := scanCommentSchema["properties"].(map[string]any)
	items := properties["risk_flags"].(map[string]any)["items"].(map[string]any)
	want := []string{"volatility", "earnings", "gap_risk", "thin_liquidity", "high_short_interest", "sector_weakness", "extended_from_base", "insider_selling", "institutional_selling", "profit_taking", "wide_stop", "event_risk", "dilution", "debt", "regulatory", "uncertain_catalyst"}
	if !reflect.DeepEqual(items["enum"], want) {
		t.Fatal(items)
	}
}
