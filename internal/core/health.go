package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const RequiredSchemaVersion = 17

// Ping always reaches Redis while a client exists, so a healthy reply reopens a cache an
// earlier error closed instead of readiness failing for the rest of the 30 s penalty.
func (c *Cache) Ping(ctx context.Context) error {
	c.mu.Lock()
	usable := c.client != nil && !c.closed
	c.mu.Unlock()
	if !usable {
		return ErrCacheUnavailable
	}
	if err := c.client.Ping(ctx).Err(); err != nil {
		c.failed(ctx, "ping", err)
		return ErrCacheUnavailable
	}
	c.succeeded()
	return nil
}

type readinessState struct {
	mu            sync.Mutex
	expires       time.Time
	code          int
	body          map[string]any
	missingSchema sync.Once
}

func readiness(app *App, w http.ResponseWriter, r *http.Request) {
	state := &app.readiness
	state.mu.Lock()
	defer state.mu.Unlock()
	if time.Now().Before(state.expires) {
		w.Header().Set("Cache-Control", "no-store")
		JSON(w, state.code, state.body)
		return
	}
	code, body := probeReadiness(app, r)
	ttl := 10 * time.Second
	if code != http.StatusOK {
		ttl = 2 * time.Second
	}
	state.code, state.body, state.expires = code, body, time.Now().Add(ttl)
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, code, body)
}

func probeReadiness(app *App, r *http.Request) (int, map[string]any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	checks := map[string]string{"knowledge": "failed", "model": "unconfigured", "redis": "disabled", "supabase": "unconfigured", "schema": "unconfigured", "tradingview": "degraded"}
	if app.KnowledgeReady != nil && app.KnowledgeReady() {
		checks["knowledge"] = "ok"
	}
	if app.Get("DEEPSEEK_API_KEY", "") != "" {
		checks["model"] = "configured"
	}
	if app.Cache != nil && app.Cache.Status()["configured"] == true {
		checks["redis"] = "failed"
		if app.Cache.Ping(ctx) == nil {
			checks["redis"] = "ok"
		}
	}
	// Both probes run in sequence under ctx's single 2 s budget, as before. Going through the
	// shared policy lets an open circuit report the dependency without waiting on it.
	copy := app.Upstream().Client(app.Client, UpstreamCall{})
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	project, err := SupabaseProjectURL(app)
	if err == nil && app.Get("SUPABASE_SERVICE_ROLE_KEY", "") != "" {
		checks["supabase"], checks["schema"] = "failed", "failed"
		request, err := http.NewRequestWithContext(ctx, "POST", project+"/rest/v1/rpc/schema_version", strings.NewReader("{}"))
		if err == nil {
			key := app.Get("SUPABASE_SERVICE_ROLE_KEY", "")
			request.Header.Set("apikey", key)
			request.Header.Set("Authorization", "Bearer "+key)
			request.Header.Set("Content-Type", "application/json")
			if response, err := copy.Do(request); err == nil {
				payload, readErr := io.ReadAll(io.LimitReader(response.Body, 4097))
				_ = response.Body.Close()
				if readErr == nil && len(payload) <= 4096 {
					var version int64
					var missing struct {
						Code string `json:"code"`
					}
					if response.StatusCode == 200 && json.Unmarshal(payload, &version) == nil {
						checks["supabase"] = "ok"
						if version >= RequiredSchemaVersion {
							checks["schema"] = "ok"
						}
					} else if response.StatusCode == 404 && json.Unmarshal(payload, &missing) == nil && missing.Code == "PGRST202" {
						checks["supabase"], checks["schema"] = "ok", "degraded"
						app.readiness.missingSchema.Do(func() { Logger(app).Warn("schema_version RPC not installed", "code", "SCHEMA_RPC_MISSING") })
					}
				}
			}
		}
	}
	var feed map[string]any
	if _, err := FetchJSON(ctx, copy, "GET", strings.TrimRight(app.Get("TV_SERVICE_URL", "http://127.0.0.1:8001"), "/")+"/health", nil, nil, &feed); err == nil && feed["status"] == "ok" && feed["state"] != "degraded" {
		checks["tradingview"] = "ok"
	}
	status, code := "ready", 200
	for _, dependency := range []string{"knowledge", "model", "redis", "supabase", "schema"} {
		if checks[dependency] == "failed" || checks[dependency] == "unconfigured" {
			status, code = "unavailable", 503
		}
	}
	alerts := app.ActiveAlerts()
	if code == 200 && (checks["tradingview"] == "degraded" || checks["schema"] == "degraded" || len(alerts) > 0) {
		status = "degraded"
	}
	body := map[string]any{"status": status, "dependencies": checks, "requiredSchemaVersion": RequiredSchemaVersion}
	if len(alerts) > 0 {
		body["alerts"] = alerts
	}
	if checks["schema"] == "degraded" {
		body["schemaDetail"] = "schema_version RPC not installed"
	}
	return code, body
}
