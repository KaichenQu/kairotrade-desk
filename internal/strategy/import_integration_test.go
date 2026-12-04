package strategy_test

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"kairotrade/internal/strategy"
	"kairotrade/internal/strategy/importer"
)

type fixtureModel map[string]any

func (m fixtureModel) CompleteJSON(context.Context, string, string, map[string]any) (map[string]any, error) {
	return m, nil
}
func importAnswer(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("importer/testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	if err = json.Unmarshal(raw, &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func TestImportedScriptTrades(t *testing.T) {
	for _, tc := range []struct{ name, path string }{{"core-v2", "Capital41_Core_Strategy_v2.pine"}, {"fusion-v3", "Capital41_Fusion_Core_Strategy_v3.pine"}} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile("../../third_party/capital41/" + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			m := fixtureModel(importAnswer(t, tc.name))
			r, err := importer.Import(context.Background(), m, string(raw))
			if err != nil || len(r.Problems) > 0 || len(r.Rules) == 0 {
				t.Fatalf("error=%v problems=%+v", err, r.Problems)
			}
			want := strategy.CoreV2()
			if tc.name == "fusion-v3" {
				raw, err = os.ReadFile("testdata/fusion-core-v3.json")
				if err != nil {
					t.Fatal(err)
				}
				want, err = strategy.Decode(raw)
				if err != nil {
					t.Fatal(err)
				}
			}
			r.Definition.Source = want.Source
			total := 0
			for _, seed := range []int64{1, 17, 40} {
				bars := strategy.ImportFixtureBars(18000, seed)
				got, err := strategy.Evaluate(r.Definition, bars)
				if err != nil {
					t.Fatal(err)
				}
				expected, err := strategy.Evaluate(want, bars)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got.Trades, expected.Trades) || !reflect.DeepEqual(got.State, expected.State) {
					t.Fatalf("trade mismatch seed=%d", seed)
				}
				total += len(got.Trades)
			}
			if total == 0 {
				t.Fatal("fixture never traded")
			}
			t.Logf("54000 bars, %d identical trades", total)
		})
	}
}
