package market

import (
	"context"
	"strings"

	"kairotrade/internal/core"
)

// SignalBars reads scheduled series without refetching; other instruments use the shared feed lane.
func (s *Service) SignalBars(ctx context.Context, symbol, exchange, interval string, count int) (M, error) {
	if core.UserFrom(ctx).ID == "" {
		return nil, errNoBars
	}
	symbol, exchange = strings.ToUpper(symbol), strings.ToUpper(exchange)
	in := barInput{symbol, exchange, interval, count}
	id := exchange + ":" + symbol + ":" + interval
	if s.canUseSeries(ctx, id) {
		series, ok := s.storedSeries(ctx, ohlcvPrefix+id)
		if !ok {
			return nil, errNoBars
		}
		value := series.bars(count)
		value["fetchedAt"] = series.UpdatedAt
		return value, nil
	}
	value, err := s.loadFeedBars(ctx, in)
	if err == nil {
		value["fetchedAt"] = iso(s.now())
	}
	return value, err
}
