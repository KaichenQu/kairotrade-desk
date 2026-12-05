package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"kairotrade/internal/accounts"
	"kairotrade/internal/ai"
	"kairotrade/internal/core"
	"kairotrade/internal/market"
	"kairotrade/internal/scan"
	"kairotrade/internal/strategy"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	root, env, err := core.LoadEnvironment()
	if err != nil {
		slog.Error("startup_failed", "code", "CONFIGURATION_INVALID")
		os.Exit(1)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.ResponseHeaderTimeout = 5 * time.Minute
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 12
	app := &core.App{Root: root, Env: env, Client: &http.Client{Transport: transport}}
	if app.Get("KAIRO_LOCAL_SUBSCRIPTIONS", "") == "true" && app.Get("NODE_ENV", "") == "development" && app.Get("HOST", "127.0.0.1") != "127.0.0.1" {
		slog.Error("startup_failed", "code", "LOCAL_BIND_INVALID")
		os.Exit(1)
	}
	app.Cache = core.NewCache(app.Get("REDIS_URL", "redis://127.0.0.1:6379"))
	defer app.Cache.Close()
	// The signal context stops the background loops. Requests run under their own context, so
	// SIGTERM lets them finish instead of cancelling them, until core.Shutdown's drain expires.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	requests, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	publicMarket := market.New(app)
	data := scan.NewData(app, scan.NewFinnhubReader(app))
	scanner := scan.New(app, data, scan.PaidCommenter(app))
	strategies := strategy.New(app, data)
	configureStrategyImport(app, strategies)
	server := &http.Server{Addr: net.JoinHostPort(app.Get("HOST", "127.0.0.1"), app.Get("PORT", "3000")), Handler: applicationHandler(app, publicMarket, scanner, strategies), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 20, BaseContext: func(net.Listener) context.Context { return requests }}
	var workers sync.WaitGroup
	workers.Add(8)
	go func() {
		defer workers.Done()
		core.RunWorker(ctx, app, "disclosures", publicMarket.RunDisclosureRefresh)
	}()
	go func() { defer workers.Done(); core.RunWorker(ctx, app, "public_market", publicMarket.RunPublicSync) }()
	go func() { defer workers.Done(); core.RunWorker(ctx, app, "ohlcv_series", publicMarket.RunOHLCVSync) }()
	go func() { defer workers.Done(); core.RunWorker(ctx, app, "watch_picks", publicMarket.RunWatchPicks) }()
	go func() { defer workers.Done(); core.RunWorker(ctx, app, "feed_monitor", publicMarket.RunFeedMonitor) }()
	go func() {
		defer workers.Done()
		core.RunWorker(ctx, app, "cache_stats", func(ctx context.Context) { core.RunCacheStats(ctx, app) })
	}()
	go func() { defer workers.Done(); core.RunWorker(ctx, app, "scan", scanner.Run) }()
	go func() { defer workers.Done(); core.RunWorker(ctx, app, "strategies", strategies.Run) }()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		_ = core.Shutdown(app, server, cancelRequests, drainTimeout)
	}()
	slog.Info("startup", "model", app.Get("DEEPSEEK_API_KEY", "") != "", "supabase", app.Get("SUPABASE_URL", "") != "" && app.Get("SUPABASE_SERVICE_ROLE_KEY", "") != "", "payments", app.Get("PAYMENTS_ENABLED", "false") == "true", "r2", app.Get("R2_ACCOUNT_ID", "") != "" && app.Get("R2_ACCESS_KEY_ID", "") != "" && app.Get("R2_SECRET_ACCESS_KEY", "") != "", "tradingview", app.Get("TV_SERVICE_URL", "") != "", "redis", app.Cache.Status()["configured"], "knowledge", app.KnowledgeReady != nil && app.KnowledgeReady(), "schema_version", core.RequiredSchemaVersion)
	err = server.ListenAndServe()
	stop()
	<-shutdownDone
	workers.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server_failed", "code", "LISTEN_FAILED")
	}
}

const drainTimeout = 10 * time.Second

func applicationHandler(app *core.App, publicMarket *market.Service, scanner *scan.Service, strategies *strategy.Service) http.Handler {
	mux := http.NewServeMux()
	accountService := accounts.New(app)
	publicMarket.SetOHLCVWatchlist(accountService.OwnerWatchlist)
	accountService.Register(mux)
	publicMarket.Register(mux)
	scanner.Register(mux)
	strategies.Register(mux)
	ai.New(app, publicMarket).Register(mux)
	return core.Handler(app, mux)
}

func paidCommenter(app *core.App) scan.Commenter { return scan.PaidCommenter(app) }
