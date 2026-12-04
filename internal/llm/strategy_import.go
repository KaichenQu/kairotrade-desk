package llm

import (
	"context"
	"errors"

	"kairotrade/internal/core"
)

// StrategyImporter adapts the paid structured-output client to importer.Model.
// The importer owns validation and the single repair attempt.
type StrategyImporter struct{ client *Anthropic }

func NewStrategyImporter(app *core.App) *StrategyImporter {
	client := NewAnthropic(app)
	client.route = "strategy_import"
	client.model = app.Get("STRATEGY_IMPORT_MODEL", client.Model())
	return &StrategyImporter{client: client}
}

func (c *StrategyImporter) CompleteJSON(ctx context.Context, system, user string, schema map[string]any) (map[string]any, error) {
	// A 64-KiB script can expand sixfold when JSON quoted, then twice again when
	// encoded as a Messages body. Bound the entire request, including one repair.
	result, _, err := c.client.CompleteJSONBounded(ctx, system, []any{map[string]any{"role": "user", "content": user}}, 1<<20, 8192, schema)
	if err != nil {
		var stopped *structuredStopError
		if errors.As(err, &stopped) {
			return nil, stopped
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("strategy import unavailable")
	}
	return result, nil
}
