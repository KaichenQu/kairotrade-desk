package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

type memoryStore struct {
	rows         []Strategy
	signals      []Signal
	updates      []RunUpdate
	fail         bool
	saves, seeds int
}

func (m *memoryStore) Seed(_ context.Context, d Definition) error {
	m.seeds++
	if m.fail {
		return ErrUnavailable
	}
	for i := range m.rows {
		if m.rows[i].Slug == "c41-core-v2" {
			m.rows[i].Name = d.Name
			m.rows[i].Definition = d
			return nil
		}
	}
	m.rows = append(m.rows, Strategy{ID: "builtin", Slug: "c41-core-v2", Name: d.Name, Visibility: "public", Status: "active", Definition: d})
	return nil
}
func (m *memoryStore) List(context.Context) ([]Strategy, error) {
	if m.fail {
		return nil, ErrUnavailable
	}
	return m.rows, nil
}
func (m *memoryStore) Signals(_ context.Context, id string, active bool) ([]Signal, error) {
	if m.fail {
		return nil, ErrUnavailable
	}
	out := []Signal{}
	for _, r := range m.signals {
		inPlay := r.Status == "pending" || r.Status == "open"
		if r.StrategyID == id && r.Status != "unresolved" && active == inPlay {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SignalAt.After(out[j].SignalAt) })
	if !active && len(out) > 100 {
		out = out[:100]
	}
	return out, nil
}
func (m *memoryStore) DisplayActive(_ context.Context, id string) ([]Signal, error) {
	if m.fail {
		return nil, ErrUnavailable
	}
	out := []Signal{}
	for _, row := range m.signals {
		if row.StrategyID == id && (row.Status == "pending" || row.Status == "open" || row.Status == "unresolved") {
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SignalAt.After(out[j].SignalAt) })
	return out[:min(len(out), 500)], nil
}
func (m *memoryStore) History(_ context.Context, id string, _ time.Time) ([]Signal, error) {
	out := []Signal{}
	for _, r := range m.signals {
		if r.StrategyID == id {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *memoryStore) Save(_ context.Context, u []RunUpdate) error {
	if m.fail {
		return ErrUnavailable
	}
	m.saves++
	m.updates = u
	for _, run := range u {
		for i := range m.rows {
			if m.rows[i].ID == run.StrategyID {
				m.rows[i].LastRunAt = run.LastRunAt
				m.rows[i].LastBarAt = run.LastBarAt
			}
		}
		kept := []Signal{}
		for _, r := range m.signals {
			remove := false
			for _, id := range run.DeletePending {
				if r.StrategyID == run.StrategyID && r.Status == "pending" && r.ID == id {
					remove = true
				}
			}
			if !remove {
				kept = append(kept, r)
			}
		}
		m.signals = kept
		for _, r := range run.Signals {
			found := false
			for i, old := range m.signals {
				if old.StrategyID != r.StrategyID || signalKey(old) != signalKey(r) {
					continue
				}
				found = true
				if finalStatus(old.Status) || (old.Status == "open" && r.Status == "pending") {
					break
				}
				if old.replayThrough != nil && (r.replayThrough == nil || r.replayThrough.Before(*old.replayThrough)) {
					r.replayThrough = old.replayThrough
				}
				r.ID = old.ID
				r.ReferencePrice = old.ReferencePrice
				if old.EntryAt != nil {
					r.EntryAt = old.EntryAt
					r.EntryPrice = old.EntryPrice
				}
				m.signals[i] = r
				break
			}
			if !found {
				r.ID = fmt.Sprintf("signal-%d", len(m.signals)+1)
				m.signals = append(m.signals, r)
			}
		}
	}
	return nil
}
func (m *memoryStore) Visibility(_ context.Context, id, v string) error {
	if m.fail {
		return ErrUnavailable
	}
	for i := range m.rows {
		if m.rows[i].ID == id {
			m.rows[i].Visibility = v
		}
	}
	return nil
}

func (m *memoryStore) Activate(_ context.Context, id string) error {
	if m.fail {
		return ErrUnavailable
	}
	for i := range m.rows {
		if m.rows[i].ID == id && m.rows[i].Status == "draft" {
			m.rows[i].Status = "active"
			return nil
		}
	}
	return ErrNotDraft
}

func (m *memoryStore) CreateDraft(_ context.Context, slug string, def Definition, owner string) (Strategy, error) {
	if m.fail {
		return Strategy{}, ErrUnavailable
	}
	for _, row := range m.rows {
		if row.Slug == slug {
			return Strategy{}, ErrSlugConflict
		}
	}
	row := Strategy{ID: fmt.Sprintf("draft-%d", len(m.rows)+1), Slug: slug, Name: def.Name, OwnerUserID: &owner, Status: "draft", Visibility: "private", Definition: def}
	m.rows = append(m.rows, row)
	return row, nil
}

type fixtureBars struct {
	batch      BarBatch
	err        error
	calls      int
	requested  []string
	start, end time.Time
}

func (f *fixtureBars) Fetch(_ context.Context, s []string, start, end time.Time) (BarBatch, error) {
	f.calls++
	f.requested = s
	f.start = start
	f.end = end
	return f.batch, f.err
}
func ny(t *testing.T, date, clock string) time.Time {
	t.Helper()
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	v, err := time.ParseInLocation("2006-01-02 15:04", date+" "+clock, zone)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func serviceFixture(t *testing.T) (*Service, *memoryStore, *fixtureBars) {
	t.Helper()
	app := &core.App{Env: map[string]string{"SUPABASE_URL": "http://fixture", "SUPABASE_SERVICE_ROLE_KEY": "fixture", "APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture"}, Cache: core.NewCache(""), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	t.Cleanup(func() { app.Cache.Close() })
	store := &memoryStore{rows: []Strategy{{ID: "builtin", Slug: "c41-core-v2", Name: CoreV2().Name, Status: "active", Visibility: "public", Definition: CoreV2()}}, signals: []Signal{}}
	source := &fixtureBars{batch: BarBatch{Bars: map[string][]Bar{}, Errors: map[string]error{}}}
	service := &Service{app: app, store: store, source: source, now: func() time.Time { return ny(t, "2026-11-11", "16:17") }, candidates: func(context.Context) ([]string, error) { return []string{}, nil }}
	return service, store, source
}
func loadServiceBars(t *testing.T) map[string][]Bar {
	t.Helper()
	raw, err := os.ReadFile("testdata/service-bars.json")
	if err != nil {
		t.Fatal(err)
	}
	var bars map[string][]Bar
	if err = json.Unmarshal(raw, &bars); err != nil {
		t.Fatal(err)
	}
	return bars
}
func TestServiceFixtureMatchesEngine(t *testing.T) {
	s, store, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	stats, err := s.execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Strategies != 1 || stats.Symbols != 4 || stats.Skipped != 1 || stats.Errors != 0 {
		t.Fatal(stats)
	}
	if store.saves != 1 {
		t.Fatal("not one atomic save")
	}
	direct := []Signal{}
	cutoff, _ := tradingStart(s.now(), 10)
	for _, symbol := range []string{"SPY", "QQQ", "IWM"} {
		bars := sessionBars(source.batch.Bars[symbol], s.now())
		result, err := Evaluate(CoreV2(), bars)
		if err != nil {
			t.Fatal(err)
		}
		for _, trade := range result.Trades {
			at := trade.SignalTime.Add(30 * time.Minute).UTC()
			index := -1
			for i, bar := range bars {
				if bar.Time.Equal(trade.SignalTime) {
					index = i
					break
				}
			}
			if index < result.Stable || at.Before(cutoff) {
				continue
			}
			status := "open"
			if trade.ExitTime != nil {
				status = "exit"
				if trade.ExitReason == "stop" || trade.ExitReason == "target" {
					status = trade.ExitReason
				}
			}
			direct = append(direct, Signal{StrategyID: "builtin", Symbol: symbol, Direction: trade.Direction, SignalAt: at, Status: status, ReferencePrice: bars[index].Close, EntryAt: trade.FillTime, EntryPrice: trade.FillPrice, StopPrice: trade.Stop, TargetPrice: trade.Target, ExitAt: trade.ExitTime, ExitPrice: trade.ExitPrice})
		}
		if pending := result.State.Pending; pending != nil && pending.Action == "entry" {
			at := pending.SignalTime.Add(30 * time.Minute).UTC()
			if !at.Before(cutoff) {
				direct = append(direct, Signal{StrategyID: "builtin", Symbol: symbol, Direction: pending.Direction, SignalAt: at, Status: "pending", ReferencePrice: pending.ReferencePrice, StopPrice: pending.Stop, TargetPrice: pending.Target})
			}
		}
		for i := range direct {
			if direct[i].Symbol == symbol && !finalStatus(direct[i].Status) {
				direct[i].replayThrough = timePtr(bars[len(bars)-1].Time.Add(30 * time.Minute).UTC())
			}
		}
	}
	states := map[string]bool{}
	for _, row := range direct {
		states[row.Status] = true
	}
	if !states["open"] || !states["pending"] {
		t.Fatal("fixture must cover open and pending", direct)
	}

	if len(direct) == 0 || !reflect.DeepEqual(store.updates[0].Signals, direct) {
		t.Fatalf("service drift: %d rows", len(direct))
	}
	if store.rows[0].LastBarAt == nil || source.start.IsZero() || !source.end.Equal(s.now().Add(-16*time.Minute)) {
		t.Fatal("window or watermark")
	}
	t.Logf("three-symbol fixture: %d persisted signals", len(direct))
}
func TestServiceOutageAndBadSymbol(t *testing.T) {
	for _, symbolError := range []bool{false, true} {
		t.Run(fmt.Sprint(symbolError), func(t *testing.T) {
			s, store, source := serviceFixture(t)
			source.batch.Bars = loadServiceBars(t)
			if symbolError {
				source.batch.Errors["QQQ"] = ErrUnavailable
			} else {
				source.err = ErrUnavailable
			}
			if _, err := s.execute(context.Background()); !errors.Is(err, ErrUnavailable) || store.saves != 0 {
				t.Fatal("outage wrote", err, store.saves)
			}
		})
	}
	s, store, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	source.batch.Bars["QQQ"][240].High = 0
	source.batch.Bars["IWM"][240].Low = 0
	stats, err := s.execute(context.Background())
	if err != nil || stats.Errors != 2 || store.saves != 1 || len(store.updates[0].Signals) == 0 {
		t.Fatal(stats, err)
	}
	for _, r := range store.updates[0].Signals {
		if r.Symbol != "SPY" {
			t.Fatal("bad symbol saved", r)
		}
	}
}
func TestServiceSkipsAndUnresolved(t *testing.T) {
	s, store, source := serviceFixture(t)
	fixture := loadServiceBars(t)
	source.batch.Bars["SPY"] = fixture["SPY"][:99]
	store.signals = []Signal{{ID: "stale", StrategyID: "builtin", Symbol: "DIA", Direction: "long", Status: "open", SignalAt: ny(t, "2026-09-01", "10:00"), EntryAt: timePtr(ny(t, "2026-09-01", "10:00")), EntryPrice: pointer(100)}}
	missing, _ := tradingStart(s.now(), 5)
	if err := s.app.Cache.SetShared(context.Background(), "public:strategies:missing:v1:DIA", missing, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	stats, err := s.execute(context.Background())
	if err != nil || stats.Skipped != 4 {
		t.Fatal(stats, err)
	}
	if len(store.updates[0].Signals) != 1 || store.updates[0].Signals[0].Status != "unresolved" || store.updates[0].Signals[0].ExitPrice != nil {
		t.Fatal(store.updates)
	}
	// A recent but short history must be skipped without evaluating an unstable definition.
	s, store, source = serviceFixture(t)
	source.batch.Bars["SPY"] = fixture["SPY"][len(fixture["SPY"])-99:]
	stats, err = s.execute(context.Background())
	if err != nil || stats.Skipped != 4 || len(store.updates[0].Signals) != 0 {
		t.Fatal(stats, err)
	}
}
func TestUniverseOrderAndCap(t *testing.T) {
	candidates := []string{"QQQ", "NVDA", "SPY", "AMD"}
	if got := universe(candidates, []string{"DIA", "OLD"}); !reflect.DeepEqual(got, []string{"SPY", "QQQ", "IWM", "DIA", "NVDA", "AMD", "OLD"}) {
		t.Fatal(got)
	}
	candidates = nil
	for i := 0; i < 80; i++ {
		candidates = append(candidates, fmt.Sprintf("S%02d", i))
	}
	got := universe(candidates, []string{"S00", "OPEN", "OPEN"})
	if len(got) != 61 || got[59] != "S55" || got[60] != "OPEN" {
		t.Fatal(got)
	}
}
func TestSessionBars(t *testing.T) {
	for _, tc := range []struct{ date, last string }{{"2026-11-11", "15:30"}, {"2026-11-27", "12:30"}} {
		t.Run(tc.date, func(t *testing.T) {
			rows := []Bar{}
			for at := ny(t, tc.date, "09:00"); !at.After(ny(t, tc.date, "16:30")); at = at.Add(30 * time.Minute) {
				if at.Format("15:04") != "11:00" {
					rows = append(rows, Bar{Time: at})
				}
			}
			got := sessionBars(rows, ny(t, tc.date, "17:00"))
			want := 12
			if tc.last == "12:30" {
				want = 6
			}
			if len(got) != want || got[0].Time.Format("15:04") != "09:30" || got[len(got)-1].Time.Format("15:04") != tc.last {
				t.Fatal(got)
			}
			for _, b := range got {
				if b.Time.Format("15:04") == "11:00" {
					t.Fatal("gap filled")
				}
			}
		})
	}
	rows := []Bar{{Time: ny(t, "2026-11-11", "09:30")}, {Time: ny(t, "2026-11-11", "10:00")}, {Time: ny(t, "2026-11-11", "10:01")}, {Time: ny(t, "2026-11-26", "10:00")}}
	if got := sessionBars(rows, ny(t, "2026-11-11", "10:15")); len(got) != 0 {
		t.Fatal("not final", got)
	}
	if got := sessionBars(rows, ny(t, "2026-11-11", "10:16")); len(got) != 1 {
		t.Fatal("cutoff inclusive", got)
	}
	if _, err := tradingStart(ny(t, "2026-01-02", "12:00"), 40); err == nil {
		t.Fatal("calendar range silently invented")
	}
}
func timePtr(t time.Time) *time.Time { return &t }

func TestEmptyProviderPreservesStoredSignals(t *testing.T) {
	for _, spyMissing := range []bool{false, true} {
		t.Run(fmt.Sprint(spyMissing), func(t *testing.T) {
			s, store, source := serviceFixture(t)
			if spyMissing {
				source.batch.Bars["QQQ"] = loadServiceBars(t)["QQQ"]
			}
			stamp := s.now().Add(-time.Hour)
			store.rows[0].LastRunAt = &stamp
			store.signals = []Signal{{ID: "open", StrategyID: "builtin", Symbol: "SPY", Status: "open", EntryPrice: pointer(400)}}
			before, _ := json.Marshal(store.signals)
			if _, err := s.execute(context.Background()); !errors.Is(err, ErrUnavailable) {
				t.Fatal(err)
			}
			after, _ := json.Marshal(store.signals)
			if store.saves != 0 || string(before) != string(after) || !store.rows[0].LastRunAt.Equal(stamp) {
				t.Fatal("outage mutated state")
			}
		})
	}
}
func TestExecuteTwiceIdempotent(t *testing.T) {
	s, store, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	first, _ := json.Marshal(store.signals)
	if len(store.signals) == 0 {
		t.Fatal("fixture empty")
	}
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, _ := json.Marshal(store.signals)
	if string(first) != string(second) || store.saves != 2 {
		t.Fatal("identical runs changed rows")
	}
}
func TestInvalidDefinitionAdvancesRun(t *testing.T) {
	s, store, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	store.rows[0].Definition.Timeframe = "invalid"
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.refresh(context.Background(), false)
	s.refresh(context.Background(), false)
	if store.saves != 1 || store.rows[0].LastRunAt == nil || len(store.signals) != 0 || source.calls != 1 || strings.Count(logs.String(), "strategy_definition_invalid") != 1 {
		t.Fatal(store.saves, source.calls, logs.String())
	}
}

func (m *memoryStore) ListVisible(ctx context.Context, _ core.User, _ bool) ([]Strategy, error) {
	return m.List(ctx)
}
func (m *memoryStore) FindVisible(ctx context.Context, slug string, _ core.User, _ bool) (*Strategy, error) {
	rows, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Slug == slug {
			return &row, nil
		}
	}
	return nil, nil
}
func (m *memoryStore) OpenCounts(ctx context.Context, ids []string) (map[string]int, error) {
	counts := map[string]int{}
	for _, id := range ids {
		rows, err := m.Signals(ctx, id, true)
		if err != nil {
			return nil, err
		}
		counts[id] = countOpen(rows)
	}
	return counts, nil
}
