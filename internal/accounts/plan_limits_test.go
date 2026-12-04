package accounts

import (
	"bytes"
	"encoding/json"
	"strconv"
	"testing"

	"kairotrade/internal/core"
)

func TestPlanLimitMigrationTransition(t *testing.T) {
	for _, tc := range []struct {
		plan  string
		limit int
	}{{"pro", 30}, {"max", 30}, {"pro", 100}, {"max", 200}} {
		t.Run(tc.plan+strconv.Itoa(tc.limit), func(t *testing.T) {
			state := planCreditFixture(tc.plan)
			state["planFlashLimit"], state["planFlashRemaining"] = tc.limit, tc.limit-1
			state["dailyFreeQuestionsLimit"], state["freeQuestionsRemaining"] = 10, 10
			b, _ := json.Marshal(state)
			var raw any
			decoder := json.NewDecoder(bytes.NewReader(b))
			decoder.UseNumber()
			_ = decoder.Decode(&raw)
			service := New(&core.App{})
			result, err := service.creditResponse(raw, 200)
			if err != nil || core.Number(result["planFlashLimit"]) != float64(tc.limit) || core.Number(result["planFlashRemaining"]) != float64(tc.limit-1) || result["model"] != core.ModelKairoLow {
				t.Fatal(result, err)
			}
		})
	}
}
func TestPlanPricesAndBasicLabel(t *testing.T) {
	_, mux := fixture(sbEnv(), nil)
	w := invoke(mux, "GET", "/api/packs", nil, "", "alice", "")
	data := decoded(t, w)
	plans := core.Array(data["plans"])
	if w.Code != 200 || core.Object(data["basic"])["label"] != "Basic" || core.Number(core.Object(plans[0])["priceCny"]) != 50 || core.Number(core.Object(plans[0])["dailyFlash"]) != 100 || core.Number(core.Object(plans[1])["dailyFlash"]) != 200 || core.Number(core.Object(plans[1])["dailyStrong"]) != 20 {
		t.Fatal(data)
	}
}
