package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"kairotrade/internal/core"
)

type evidenceProbe struct {
	researchMarket
	read func(context.Context, string, string) (M, error)
}

func TestEvidenceWorkerPanicKeepsOtherSources(t *testing.T) {
	var logs bytes.Buffer
	s := &Service{app: &core.App{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}, market: evidenceProbe{read: func(_ context.Context, kind, _ string) (M, error) {
		if kind == "fundamental" {
			panic("private fixture data")
		}
		return M{"source": M{"id": kind}, "items": []any{M{"value": 1}}}, nil
	}}}
	data := M{}
	var sources []string
	s.collectResearchEvidence(context.Background(), ResearchInput{Symbol: "NVDA"}, data, func(frame M) {
		sources = append(sources, frame["source"].(M)["id"].(string))
	})
	if !reflect.DeepEqual(sources, []string{"cot", "events-news", "macro", "calendar"}) || data["filings"] != nil {
		t.Fatal(data, sources)
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	var event M
	if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &event) != nil || event["msg"] != "research_evidence_panic" || event["source"] != "fundamental" {
		t.Fatal(logs.String())
	}
	if strings.Contains(logs.String(), "private fixture data") {
		t.Fatal("panic payload leaked into the log")
	}
}

func (p evidenceProbe) ResearchEvidence(ctx context.Context, kind, symbol string) (M, error) {
	return p.read(ctx, kind, symbol)
}

func TestEvidenceSharesOneDeadlineAndBoundsConcurrency(t *testing.T) {
	for _, tc := range []struct {
		name   string
		parent time.Duration
		want   time.Duration
	}{
		{"overall deadline", time.Minute, 12 * time.Second},
		{"shorter parent deadline", 2 * time.Second, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var active, peak, calls atomic.Int32
				s := &Service{market: evidenceProbe{read: func(ctx context.Context, _, _ string) (M, error) {
					calls.Add(1)
					running := active.Add(1)
					defer active.Add(-1)
					for old := peak.Load(); running > old; old = peak.Load() {
						if peak.CompareAndSwap(old, running) {
							break
						}
					}
					<-ctx.Done()
					return nil, ctx.Err()
				}}}
				ctx, cancel := context.WithTimeout(context.Background(), tc.parent)
				defer cancel()
				data := M{"limitation": "No evidence"}
				start := time.Now()
				s.collectResearchEvidence(ctx, ResearchInput{Symbol: "NVDA"}, data, func(M) { t.Error("timed-out evidence was streamed") })
				if elapsed := time.Since(start); elapsed != tc.want {
					t.Fatalf("collection took %v, want one shared deadline of %v", elapsed, tc.want)
				}
				if peak.Load() != 3 || calls.Load() != 3 || active.Load() != 0 {
					t.Fatal("concurrency or queued cancellation", peak.Load(), calls.Load(), active.Load())
				}
				if !reflect.DeepEqual(data, M{"limitation": "No evidence"}) {
					t.Fatal(data)
				}
			})
		})
	}
}

func TestEvidenceKeepsSourceOrderAfterOutOfOrderCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		othersDone := make(chan struct{})
		var others atomic.Int32
		s := &Service{market: evidenceProbe{read: func(ctx context.Context, kind, symbol string) (M, error) {
			if symbol != "NVDA" {
				t.Errorf("unnormalized symbol %s", symbol)
			}
			if kind == "cot" {
				select {
				case <-othersDone:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			} else if others.Add(1) == 4 {
				close(othersDone)
			}
			items := make([]any, 7)
			for i := range items {
				items[i] = M{"value": i}
			}
			return M{"source": M{"id": kind}, "items": items}, nil
		}}}
		data := M{}
		var sources []string
		s.collectResearchEvidence(context.Background(), ResearchInput{Symbol: "NASDAQ:NVDA"}, data, func(frame M) {
			sources = append(sources, frame["source"].(M)["id"].(string))
		})
		want := []string{"cot", "fundamental", "events-news", "macro", "calendar"}
		if !reflect.DeepEqual(sources, want) {
			t.Fatal(sources)
		}
		for _, spec := range researchEvidence {
			items := data[spec.key].(M)["items"].([]any)
			wantCount := 6
			if spec.limit == 0 {
				wantCount = 7
			}
			if len(items) != wantCount {
				t.Fatal(spec.key, len(items))
			}
		}
	})
}
