// Package market owns read-only market data, public disclosures and local methods.
package market

import (
	"context"
	"kairotrade/internal/core"
	"kairotrade/internal/priceaction"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type M = map[string]any

type Service struct {
	app               *core.App
	watchlist         func(context.Context) ([][2]string, error)
	kicks             chan barKick
	kickPending       map[string]bool
	kickMu            sync.Mutex
	kickSlot          int64
	kickCount         int
	kickUsers         map[string]int
	feedGate          chan struct{}
	seriesStopMu      sync.Mutex
	seriesStop        string
	now               func() time.Time
	ohlcvSleep        func(context.Context, time.Duration) error
	translator        *newsTranslator
	newsFeed          newsHub
	newsBeat          time.Duration
	disclosureFlights core.Flight[disclosureLoad]
	options           core.Flight[optionChainResponse]
	structureFlights  core.Flight[M]
	macroToneBusy     atomic.Bool
	registeredMu      sync.Mutex
	registered        map[string]time.Time
	failures          core.FailureLog
	// The listing route's own guards (listing.go): budget lock, lookup slots, failure streak, pause deadline.
	listingMu          sync.Mutex
	listingSlots       chan struct{}
	listingFails       atomic.Int32
	listingPausedUntil atomic.Int64
	// feedFailAt is the unix nanosecond time of the last feed-level history failure, for the feed alert.
	feedFailAt atomic.Int64
}

func New(a *core.App) *Service {
	s := &Service{app: a, now: time.Now, ohlcvSleep: sleepOHLCV, kicks: make(chan barKick, 16), kickPending: map[string]bool{}, kickUsers: map[string]int{}, feedGate: make(chan struct{}, 1), newsBeat: newsHeartbeat, listingSlots: make(chan struct{}, listingInFlight)}
	s.translator = newNewsTranslator(s)
	return s
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("GET /api/picks", s.picks)
	mux.HandleFunc("GET /api/watch-picks", s.publicRead(s.watchPicks))
	mux.HandleFunc("GET /api/quotes", s.publicRead(s.quotes))
	mux.HandleFunc("GET /api/spark", s.publicRead(s.spark))
	mux.HandleFunc("GET /api/market-heatmap", s.publicRead(s.heatmap))
	mux.HandleFunc("GET /api/options/chain", s.optionChain)
	mux.HandleFunc("GET /api/bars", s.bars)
	mux.HandleFunc("GET /api/listing", s.listing)
	mux.HandleFunc("GET /api/news", s.publicRead(s.news))
	mux.HandleFunc("GET /api/news/stream", s.newsStream)
	mux.HandleFunc("GET /api/token", s.token)
	mux.HandleFunc("GET /api/live", s.live)
	mux.HandleFunc("GET /api/disclosures", s.publicRead(s.disclosures))
	mux.HandleFunc("GET /api/calendar", s.publicRead(s.Calendar))
	mux.HandleFunc("GET /api/cot", s.publicRead(s.COT))
	mux.HandleFunc("GET /api/agent-watch", s.publicRead(s.agentWatch))
	mux.HandleFunc("POST /api/agent-watch", s.agentWatch)
	mux.HandleFunc("GET /api/macro", s.publicRead(s.Macro))
	mux.HandleFunc("GET /api/filings", s.publicRead(s.Filings))
	mux.HandleFunc("GET /api/data-sources", s.dataSources)
	mux.HandleFunc("GET /api/form4", s.publicRead(s.Form4))
	mux.HandleFunc("GET /api/analyst", s.publicRead(s.Analyst))
	mux.HandleFunc("POST /api/price-action/evaluate", s.evaluate)
	mux.HandleFunc("GET /api/price-action/structures", s.structures)
}

func (s *Service) evaluate(w http.ResponseWriter, r *http.Request) {
	var input M
	if e := core.Decode(r, &input); e != nil {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请提供最多 500 根按时间递增的 OHLC K 线。", "Provide up to 500 OHLC bars in chronological order."), "code": "INVALID_PRICE_ACTION"})
		return
	}
	lang := core.RequestLanguage(r, core.String(input["lang"]))
	value, e := priceaction.Evaluate(input, lang)
	w.Header().Set("Cache-Control", "no-store")
	if e != nil {
		core.JSON(w, 400, M{"error": e.Error(), "code": "INVALID_PRICE_ACTION"})
		return
	}
	core.JSON(w, 200, priceaction.Display(value, lang))
}
