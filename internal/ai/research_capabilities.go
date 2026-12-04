package ai

import (
	"context"
	"net/http"
	"strings"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

func (s *Service) provider() M {
	if s.app.Get("DEEPSEEK_API_KEY", "") != "" {
		return M{"configured": true, "provider": core.ModelKairoLow, "model": core.ModelKairoLow}
	}

	return M{"configured": false, "provider": nil, "model": nil}
}
func (s *Service) fetch(ctx context.Context, endpoint string, timeout time.Duration) (M, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var result M
	client := s.app.Client
	if client == nil {
		client = http.DefaultClient
	}
	_, e := core.FetchJSON(ctx, client, "GET", endpoint, map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "application/json"}, nil, &result)
	return result, e
}
func (s *Service) capabilities(w http.ResponseWriter, r *http.Request) {
	if !core.ValidLanguage(r.URL.Query().Get("lang")) {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请选择有效的回答语言。", "Choose a supported language.")})
		return
	}
	provider := s.provider()
	health, e := s.fetch(r.Context(), strings.TrimRight(s.app.Get("TV_SERVICE_URL", "http://127.0.0.1:8001"), "/")+"/health", 1500*time.Millisecond)
	available := e == nil && health["status"] == "ok"
	modelStatus := "unconfigured"
	if boolean(provider["configured"]) {
		modelStatus = "configured"
	}
	text := core.RequestLanguage(r).Text
	tradingView := M{"id": "tradingview", "name": text("行情服务", "Market data service"), "status": "available"}
	if !available {
		tradingView["status"], tradingView["detail"] = "unavailable", text("本地数据服务未响应。", "The local data service is not responding.")
	}
	newsStatus := "unconfigured"
	if s.app.Get("FINNHUB_API_KEY", "") != "" {
		newsStatus = "configured"
	}
	secStatus := "unconfigured"
	if s.app.Get("SEC_USER_AGENT", "") != "" {
		secStatus = "configured"
	}
	provider["vision"] = llm.VisionCapabilities(s.app.Get("DEEPSEEK_API_KEY", "") != "" && s.model.Model() == "deepseek-flash")
	provider["connections"] = []any{
		M{"id": "model", "name": text("研究模型", "Research model"), "status": modelStatus},
		M{"id": "yahoo", "name": text("历史行情", "Historical data"), "status": "configured"},
		tradingView,
		M{"id": "finnhub", "name": text("新闻服务", "News service"), "status": newsStatus},
		M{"id": "sec", "name": text("官方申报", "Official filings"), "status": secStatus},
		M{"id": "bls", "name": text("宏观数据", "Economic data"), "status": "configured"},
	}
	provider["serverProviders"] = []any{}
	if s.app.Get("XAI_API_KEY", "") != "" {
		provider["serverProviders"] = []any{M{"id": core.ModelKairoHigh, "name": core.ModelKairoHigh, "available": true, "requiresPlan": "max"}}
	}
	provider["checkedAt"] = nowISO()
	if local := s.local.Status(r); local != nil {
		provider["localProviders"] = []any{local}
		if claude := s.local.ClaudeStatus(r); claude != nil {
			provider["localProviders"] = append(provider["localProviders"].([]any), claude)
		}
	}
	core.JSON(w, 200, provider)
}
