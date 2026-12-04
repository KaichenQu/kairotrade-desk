package market

import (
	"context"
	"time"
)

// Read the scan worker's retained public list directly; guest reads never register symbols.
func (s *Service) scanHotSymbols(ctx context.Context) []string {
	if marketLocation == nil {
		return nil
	}
	now := s.now()
	day := now.In(marketLocation)
	for offset := 0; offset <= 3; offset++ {
		date := day.AddDate(0, 0, -offset).Format("2006-01-02")
		var list struct {
			Date        string    `json:"date"`
			GeneratedAt time.Time `json:"generatedAt"`
			Symbols     []struct {
				Symbol string `json:"symbol"`
			} `json:"symbols"`
		}
		hit, err := s.store().Get(ctx, "public:scan:hot:v1:"+date, &list)
		if err != nil {
			return nil
		}
		if !hit || list.Date != date || now.Sub(list.GeneratedAt) >= publicSnapshotTTL {
			continue
		}
		symbols := []string{}
		seen := map[string]bool{}
		for _, item := range list.Symbols[:min(len(list.Symbols), 12)] {
			symbol := toYahoo(item.Symbol)
			if symbolRE.MatchString(symbol) && !seen[symbol] {
				seen[symbol] = true
				symbols = append(symbols, symbol)
			}
		}
		return symbols
	}
	return nil
}
