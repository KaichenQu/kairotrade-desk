package scan

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

type Source interface {
	Compute(context.Context, time.Time) (Result, error)
	Headlines(context.Context, string, time.Time) ([]string, error)
}
type Service struct {
	app                 *core.App
	source              Source
	store               *Store
	free                Commenter
	paid                Commenter
	now                 func() time.Time
	sleep               func(context.Context, time.Duration) error
	telegramURL         string
	unavailableOnce     sync.Once
	planUnavailableOnce sync.Once
	commentTimeout      time.Duration
	telegramOnce        sync.Once
	calendarOnce        sync.Once
	priceWarnings       [2]sync.Once
	hotUnavailableOnce  sync.Once
	pendingWarnings     [3]sync.Once
}

func New(app *core.App, source Source, paid Commenter) *Service {
	s := &Service{app: app, source: source, store: NewStore(app), paid: paid, now: time.Now, sleep: waitContext, telegramURL: "https://api.telegram.org", commentTimeout: CommentTimeout}
	s.freeCommentPrices()
	if app.Get("DEEPSEEK_API_KEY", "") != "" {
		s.free = llm.New(app).WithoutThinking()
	}
	return s
}
func (s *Service) configured() bool {
	return s.store.configured() && s.app.Cache != nil && s.source != nil && s.app.Get("FINNHUB_API_KEY", "") != "" && s.app.Get("APCA_API_KEY_ID", "") != "" && s.app.Get("APCA_API_SECRET_KEY", "") != ""
}
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/scan", s.get)
	mux.HandleFunc("GET /api/hot", s.getHot)
}
func (s *Service) unavailable(w http.ResponseWriter, r *http.Request) {
	s.logUnavailable()
	core.JSON(w, 503, map[string]any{"commentModel": nil, "status": "unavailable", "code": "SCAN_UNAVAILABLE", "error": core.RequestLanguage(r).Text("扫描暂不可用。", "The stock scan is temporarily unavailable."), "candidates": []any{}, "excluded": []any{}, "dates": []string{}})
}
func (s *Service) logUnavailable() {
	s.unavailableOnce.Do(func() { core.Logger(s.app).Warn("scan_unavailable") })
}

type candidateView struct {
	Candidate
	Quality   *string  `json:"quality"`
	Catalyst  *string  `json:"catalyst"`
	RiskFlags []string `json:"riskFlags"`
	Comment   *string  `json:"comment"`
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	user := core.UserFrom(r.Context())
	if user.ID == "" {
		core.JSON(w, 401, map[string]any{"code": "AUTH_REQUIRED", "error": core.RequestLanguage(r).Text("请先登录。", "Please sign in.")})
		return
	}
	date := r.URL.Query().Get("date")
	if date != "" {
		if _, err := ParseDate(date); err != nil {
			core.JSON(w, 400, map[string]any{"code": "invalid_date", "error": core.RequestLanguage(r).Text("日期无效。", "Enter a valid date.")})
			return
		}
	}
	if !s.store.configured() {
		s.unavailable(w, r)
		return
	}
	run, dates, err := s.store.Load(r.Context(), date)
	if err != nil || run == nil {
		s.unavailable(w, r)
		return
	}
	plan := "free"
	if s.app.CurrentPlan != nil {
		plan, err = s.app.CurrentPlan(r.Context(), user.ID)
		if err != nil {
			plan = "free"
			s.planUnavailableOnce.Do(func() { core.Logger(s.app).Warn("scan_plan_unavailable") })
		}
	}
	lang := core.RequestLanguage(r)
	rows := []candidateView{}
	var commentModel *string
	usePaid := (plan == "pro" || plan == "max") && run.Paid.Status == "complete"
	for _, row := range run.Rows {
		if row.Sources == nil {
			row.Sources = []string{}
		}
		if row.Flags == nil {
			row.Flags = []string{}
		}
		c := row.Free
		if usePaid {
			c = row.Paid
		}
		c = checkedComment(c, commentPrices(row.Candidate))
		v := candidateView{Candidate: row.Candidate}
		if c != nil {
			model := core.ModelKairoLow
			if usePaid {
				model = core.ModelKairoHigh
			}
			if commentModel == nil || model == core.ModelKairoHigh {
				commentModel = &model
			}
			v.Quality = &c.Quality
			catalyst, comment := c.Catalyst, c.Text
			if lang == core.English {
				catalyst, comment = c.CatalystEn, c.TextEn
				band := commentPrices(row.Candidate)
				// Legacy records may have an English catalyst or comment in the original fields.
				if catalyst == "" && validEnglishComment(c.Catalyst, band) {
					catalyst = c.Catalyst
				}
				if comment == "" && validEnglishComment(c.Text, band) {
					comment = c.Text
				}
			}
			v.Catalyst = filteredCatalyst(catalyst, commentPrices(row.Candidate))
			v.RiskFlags = currentRiskFlags(c.RiskFlags, lang)
			if v.RiskFlags == nil {
				v.RiskFlags = []string{}
			}
			if comment != "" {
				v.Comment = &comment
			}
		}
		rows = append(rows, v)
	}
	response := map[string]any{"commentModel": commentModel, "date": run.TradeDate, "phase": run.Phase, "generatedAt": run.GeneratedAt, "dates": dates, "feed": run.Feed, "optionsFlow": OptionsFlow{Enabled: run.OptionsFlowEnabled, Reason: OptionsFlowReason}, "candidates": rows, "excluded": run.Excluded, "excludedCounts": run.ExcludedCounts, "coverage": run.Coverage}
	core.JSON(w, 200, response)
}

var ErrBusy = errors.New("scan already running")

// Execute is also the CLI's write path. The lease serializes budget checks and all run replacements.
func (s *Service) Execute(ctx context.Context, day time.Time, phase string) (Run, error) {
	if phase != "intraday" && phase != "final" {
		return Run{}, errors.New("invalid scan phase")
	}
	if !s.configured() {
		s.logUnavailable()
		return Run{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, ScanTimeout)
	defer cancel()
	key := "public:scan:execution:v1"
	token, acquired, err := s.app.Cache.Acquire(ctx, key, ScanLeaseTTL)
	if err != nil {
		return Run{}, err
	}
	if !acquired {
		return Run{}, ErrBusy
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = s.app.Cache.Release(release, key, token)
	}()
	return s.execute(context.WithValue(ctx, manualScanKey{}, true), day, phase)
}
func (s *Service) execute(ctx context.Context, day time.Time, phase string) (resultRun Run, resultErr error) {
	started := time.Now()
	defer func() {
		attrs := []any{"date", day.Format("2006-01-02"), "phase", phase, "attempt", runAttempt(ctx), "duration_ms", time.Since(started).Milliseconds()}
		if resultErr != nil {
			core.Logger(s.app).Warn("scan_run_failed", append(attrs, "class", scanFailureClass(resultErr))...)
			return
		}
		excluded := 0
		for _, count := range resultRun.ExcludedCounts {
			excluded += count
		}
		core.Logger(s.app).Info("scan_run_complete", append(attrs, "candidates", len(resultRun.Rows), "excluded", excluded, "free_status", resultRun.Free.Status, "paid_status", resultRun.Paid.Status)...)
	}()
	if pending, hit, e := s.pendingRun(ctx, day.Format("2006-01-02"), phase); e != nil {
		return Run{}, scanFailure("save", e)
	} else if hit {
		applied, e := s.saveCommentRun(ctx, pending)
		if e != nil {
			return pending, scanFailure("save", e)
		}
		if applied {
			pending.AppliedPending = true
			if e = s.sendTelegram(ctx, pending); e != nil {
				core.Logger(s.app).Warn("scan_telegram_failed", "date", day.Format("2006-01-02"), "phase", phase)
			}
			return pending, nil
		}
		manual, _ := ctx.Value(manualScanKey{}).(bool)
		if !manual {
			return pending, nil
		}
	}
	// A schema probe fails before data or paid calls when migration 021 is absent.
	freeCost, paidCost, err := s.store.MonthlyCost(ctx, s.now().UTC())
	if err != nil {
		s.logUnavailable()
		return Run{}, scanFailure("save", err)
	}
	result, err := s.source.Compute(ctx, day)
	if err != nil {
		return Run{}, scanFailure("compute", err)
	}
	run := Run{TradeDate: day.Format("2006-01-02"), Phase: phase, Feed: result.Feed, GeneratedAt: s.now().UTC().Truncate(time.Microsecond), OptionsFlowEnabled: result.OptionsFlow.Enabled, Excluded: result.Excluded, ExcludedCounts: result.ExcludedCounts, Coverage: result.Coverage, Rows: []Row{}, Free: TierUsage{Status: "complete"}, Paid: TierUsage{Status: "complete"}}
	if s.free == nil {
		run.Free.Status = "unconfigured"
	}
	if s.paid == nil {
		run.Paid.Status = "unconfigured"
	}
	for _, c := range result.Candidates {
		run.Rows = append(run.Rows, Row{Candidate: c})
	}
	if s.free != nil && len(run.Rows) > 0 {
		run.Free.Status = "partial"
	}
	if s.paid != nil && len(run.Rows) > 0 {
		run.Paid.Status = "partial"
	}
	if err = s.store.Save(ctx, run); err != nil {
		return Run{}, scanFailure("save", err)
	}
	if (s.free != nil || s.paid != nil) && len(run.Rows) > 0 {
		inputPrice, outputPrice := s.freeCommentPrices()
		commentCtx, stopComments := context.WithTimeout(ctx, s.commentTimeout)
		defer stopComments()
		if s.free != nil {
			run.Free.Status = "complete"
		}
		if s.paid != nil {
			run.Paid.Status = "complete"
		}
		for i := range run.Rows {
			row := &run.Rows[i]
			if commentCtx.Err() != nil {
				break
			}
			headlines := []string{}
			if s.free != nil || s.paid != nil {
				if news, e := s.source.Headlines(commentCtx, row.Ticker, day); e == nil {
					headlines = news
				}
			}
			row.Free = s.comment(commentCtx, "free", s.free, row.Candidate, headlines, freeCost, FreeMonthlyBudgetUSD, inputPrice, outputPrice, &run.Free)
			row.Paid = s.comment(commentCtx, "paid", s.paid, row.Candidate, headlines, paidCost, PaidMonthlyBudgetUSD, PaidInputUSDPerMillion, PaidOutputUSDPerMillion, &run.Paid)
		}
		for _, row := range run.Rows {
			if row.Free == nil && run.Free.Status == "complete" {
				run.Free.Status = "partial"
			}
			if row.Paid == nil && run.Paid.Status == "complete" {
				run.Paid.Status = "partial"
			}
		}
		// Save enrichment independently of the commentary deadline; the mechanical run is already durable.
		saveCtx, stopSave := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		generated := s.now().UTC().Truncate(time.Microsecond)
		if !generated.After(run.GeneratedAt) {
			generated = run.GeneratedAt.Add(time.Microsecond)
		}
		run.GeneratedAt = generated
		if queueErr := s.app.Cache.SetShared(saveCtx, pendingRunKey(run.TradeDate, phase), snapshotRun(run, nil), ScanMarkerTTL); queueErr != nil {
			// A cache outage must not prevent a healthy database from saving enrichment.
			err = s.store.Save(saveCtx, run)
			if err != nil {
				core.Logger(s.app).Warn("scan_comment_recovery_failed", "class", "storage")
			}
		} else {
			_, err = s.saveCommentRun(saveCtx, run)
		}
		stopSave()
		if err != nil {
			return run, scanFailure("save", err)
		}
	}
	if err = s.sendTelegram(ctx, run); err != nil {
		core.Logger(s.app).Warn("scan_telegram_failed", "date", day.Format("2006-01-02"), "phase", phase)
	}
	return run, nil
}

type runFailure struct {
	class string
	cause error
}

func (e *runFailure) Error() string { return "scan " + e.class + " failed" }
func (e *runFailure) Unwrap() error { return e.cause }
func scanFailure(class string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		class = "deadline"
	}
	return &runFailure{class, err}
}
func scanFailureClass(err error) string {
	var failure *runFailure
	if errors.As(err, &failure) {
		return failure.class
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "deadline"
	}
	return "compute"
}

// Manual reruns recompute after an already-applied or superseded pending entry.
type manualScanKey struct{}
type attemptContextKey struct{}

func runAttempt(ctx context.Context) int {
	if n, ok := ctx.Value(attemptContextKey{}).(int); ok {
		return n
	}
	return 1
}
