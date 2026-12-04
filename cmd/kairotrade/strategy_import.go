package main

import (
	"context"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"kairotrade/internal/strategy"
	"kairotrade/internal/strategy/importer"
)

func configureStrategyImport(app *core.App, service *strategy.Service) {
	model := llm.NewStrategyImporter(app)
	service.SetImporter(func(ctx context.Context, script string) (strategy.ImportResult, error) {
		result, err := importer.Import(ctx, model, script)
		if err != nil {
			if ctx.Err() != nil {
				return strategy.ImportResult{}, ctx.Err()
			}
			return strategy.ImportResult{}, strategy.ErrUnavailable
		}
		out := strategy.ImportResult{Definition: result.Definition, Problems: []strategy.ImportProblem{}}
		for _, p := range result.Problems {
			out.Problems = append(out.Problems, strategy.ImportProblem{Kind: p.Kind, Construct: p.Construct, Line: p.Line, ZH: p.ZH, EN: p.EN})
		}
		return out, nil
	})
}
