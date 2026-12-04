package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"time"
)

const dailyFreeQuestions = 10

// Daily abuse backstops after migration 022; credit state still echoes legacy SQL limits.
const (
	planProDaily    = 100
	planMaxDaily    = 200
	planStrongDaily = 20
)

func creditNumber(raw any) (float64, error) {
	n, ok := raw.(json.Number)
	if !ok {
		return 0, errors.New("invalid quota response")
	}
	v, err := n.Float64()
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
		return 0, errors.New("invalid quota response")
	}
	return v, nil
}

func creditUnits(raw any) (int64, error) {
	n, ok := raw.(json.Number)
	if !ok {
		return 0, errors.New("invalid unit response")
	}
	v, err := n.Int64()
	if err != nil {
		return 0, errors.New("invalid unit response")
	}
	return v, nil
}

func (s *Service) creditPreview() bool {
	return s.app.Get("NODE_ENV", "") == "development" && s.app.Get("ALLOW_LOCAL_PREVIEW", "") == "true" &&
		s.app.Get("SUPABASE_URL", "") == "" && s.app.Get("SUPABASE_JWT_SECRET", "") == "" && s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "") == ""
}
func (s *Service) credits(w http.ResponseWriter, r *http.Request) {
	id := core.UserFrom(r.Context()).ID
	if id == "" {
		fail(w, 401, core.RequestLanguage(r).Text("请先登录。", "Not authenticated"))
		return
	}
	value, err := s.creditState(r.Context(), id)
	if err != nil {
		coded(w, 503, core.RequestLanguage(r).Text("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."), "CREDITS_UNAVAILABLE")
		return
	}
	core.JSON(w, 200, value)
}

func (s *Service) creditState(ctx context.Context, id string) (map[string]any, error) {
	a := s.integer("FREE_DEEPSEEK_PIPS_PER_DAY", 200)
	if !s.enabled() {
		return nil, errors.New("credits unavailable")
	}
	if _, _, _, err := s.creditPolicy(); err != nil {
		return nil, err
	}
	value, err := s.rpc(ctx, "get_credit_state", map[string]any{"uid": id, "daily_limit": a})
	if err != nil {
		return nil, err
	}
	return s.creditResponse(value, a)
}

func (s *Service) creditResponse(value any, a int) (map[string]any, error) {
	m := core.Object(value)
	plan, planErr := planFields(m)
	balanceUnits, b := creditUnits(m["balanceUnits"])
	remaining, c := creditNumber(m["freeDeepseekRemaining"])
	questions, d := creditNumber(m["freeQuestionsRemaining"])
	limit, e := creditNumber(m["dailyFreeQuestionsLimit"])
	welcome, f := creditNumber(m["welcomeQuestionsRemaining"])
	welcomeLimit, g := creditNumber(m["welcomeQuestionsLimit"])
	reservedUnits, h := creditUnits(m["reservedUnits"])
	unitVersion, i := creditUnits(m["unitVersion"])
	unitsPerYuan, j := creditUnits(m["unitsPerYuan"])
	// SQL remains authoritative during the API-first rollout of migration 022.
	if planErr != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || h != nil || i != nil || j != nil ||
		balanceUnits < 0 || reservedUnits < 0 || unitVersion != 1 || unitsPerYuan != 100_000_000 || m["currency"] != "CNY" ||
		remaining < 0 || remaining > float64(a) || questions < 0 || questions > limit || (limit != dailyFreeQuestions && limit != 5) ||
		(welcomeLimit != 0 && welcomeLimit != 100) || welcome < 0 || welcome > welcomeLimit || m["enabled"] != true {
		return nil, errors.New("invalid credit state")
	}
	now := s.now().UTC()
	freeResetAt := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	result := map[string]any{"balance": float64(balanceUnits) / 10_000_000,
		"balanceUnits": balanceUnits, "reservedUnits": reservedUnits, "currency": "CNY", "unitsPerYuan": unitsPerYuan,
		"freeModelRemaining": remaining, "freeQuestionsRemaining": questions, "dailyFreeQuestionsLimit": limit,
		"freeResetAt":               freeResetAt.Format(time.RFC3339),
		"welcomeQuestionsRemaining": welcome, "welcomeQuestionsLimit": welcomeLimit, "enabled": true, "model": core.ModelKairoLow}
	for k, v := range plan {
		result[k] = v
	}
	result["planLabel"] = map[string]string{"free": "Basic", "pro": "Pro", "max": "Max"}[core.String(result["plan"])]
	return result, nil
}

func planFields(m map[string]any) (map[string]any, error) {
	keys := []string{"plan", "planExpiresAt", "planFlashRemaining", "planFlashLimit", "planStrongRemaining", "planStrongLimit"}
	present := 0
	for _, key := range keys {
		if _, ok := m[key]; ok {
			present++
		}
	}
	if present == 0 { // Schema 016 stays usable during the API-first rollout.
		return map[string]any{"plan": "free", "planExpiresAt": nil, "planFlashRemaining": 0,
			"planFlashLimit": 0, "planStrongRemaining": 0, "planStrongLimit": 0}, nil
	}
	plan := core.String(m["plan"])
	flashLimit, strongLimit := float64(0), float64(0)
	switch plan {
	case "pro":
		flashLimit = planProDaily
	case "max":
		flashLimit = planMaxDaily
		strongLimit = planStrongDaily
	case "free":
	default:
		return nil, errors.New("invalid plan")
	}
	if present != len(keys) {
		return nil, errors.New("incomplete plan")
	}
	if plan == "free" {
		if m["planExpiresAt"] != nil {
			return nil, errors.New("invalid plan expiry")
		}
	} else {
		if _, err := time.Parse(time.RFC3339Nano, core.String(m["planExpiresAt"])); err != nil {
			return nil, err
		}
	}
	for _, q := range []struct {
		remaining, limit string
		expected         float64
	}{
		{"planFlashRemaining", "planFlashLimit", flashLimit}, {"planStrongRemaining", "planStrongLimit", strongLimit},
	} {
		remaining, a := creditNumber(m[q.remaining])
		limit, b := creditNumber(m[q.limit])
		if a != nil || b != nil || (limit != q.expected && !(q.limit == "planFlashLimit" && plan != "free" && limit == 30)) || remaining < 0 || remaining > limit {
			return nil, errors.New("invalid plan quota")
		}
	}
	out := map[string]any{}
	for _, key := range keys {
		out[key] = m[key]
	}
	return out, nil
}
