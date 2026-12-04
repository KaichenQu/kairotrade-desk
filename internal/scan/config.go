// Package scan screens common stocks and computes mechanical next-session levels.
package scan

import (
	"kairotrade/internal/llm"
	"kairotrade/internal/market"
	"time"
)

const (
	OptionsFlowEnabled    = false
	OptionsFlowReason     = "underlying_option_volume_unavailable"
	MomentumMinPrice      = 2.0
	MomentumMaxPrice      = 50.0
	MomentumMinRVOL       = 2.0
	MomentumMinChange     = 4.0
	MomentumMinMarketCap  = 300_000_000.0
	MinAverageVolume      = 500_000.0
	ReclaimMinPrice       = 5.0
	ReclaimMinRVOL        = 1.0
	OptionsMinPrice       = 5.0
	OptionsMinVolume      = 1_000_000.0
	OptionsMinRVOL        = 2.0
	OptionsMinChange      = 3.0
	OptionsVolumeMultiple = 2.0
	MinATRRatio           = 0.005
	EntryMultiplier       = 1.001
	MomentumATRStop       = 1.5
	ReclaimATRStop        = 0.5
	TargetRiskMultiple    = 2.0
	WideStopPercent       = 8.0
	MomentumHoldDays      = 5
	ReclaimHoldDays       = 15
	MaxCandidates         = 20
	VolumePeriod          = 30
	ATRPeriod             = 14
	ShortSMAPeriod        = 10
	MediumSMAPeriod       = 50
	LongSMAPeriod         = 200
	EarningsDays          = 7
	SnapshotBatchSize     = 100
	HistoryBatchSize      = 100
	FallbackBatchSize     = 250
	MaxMarketCapLookups   = 40
	MarketCapTTL          = 24 * time.Hour
	BarsPageSize          = 10000
	MaxBarsPages          = 32
	MaxSymbolBars         = 1000
	MaxExcluded           = 50
	ProviderAttempts      = 3
	RetryBackoff          = 250 * time.Millisecond
	ComputeTimeout        = 5 * time.Minute
	DelayedCutoff         = 16 * time.Minute
	AlpacaRequestPace     = market.AlpacaRequestPace
	ProviderTimeout       = 30 * time.Second
	MaxProviderBody       = 16 << 20
)

const (
	FreeMonthlyBudgetUSD = 20.0
	PaidMonthlyBudgetUSD = 20.0
	// Peak, uncached Flash prices: https://api-docs.deepseek.com/quick_start/pricing
	FreeInputUSDPerMillion  = 0.3
	FreeOutputUSDPerMillion = 1.2
	// The paid adapter only enables the model priced by these shared constants.
	PaidInputUSDPerMillion  = llm.AnthropicInputUSDPerMillion
	PaidOutputUSDPerMillion = llm.AnthropicOutputUSDPerMillion
	CommentOutputTokens     = 600
	MaxHeadlineChars        = 200
	MaxCatalystChars        = 300
	MaxRiskFlags            = 10
	MaxRiskFlagChars        = 120
	MaxCommentChars         = 60
	CommentTimeout          = 10 * time.Minute
	ScanTimeout             = 90 * time.Minute
	ScanLeaseTTL            = 2 * time.Hour
	ScanMarkerTTL           = 14 * 24 * time.Hour
	ScanMaxAttempts         = 3
	ScanRetryDelay          = 15 * time.Minute
)

const (
	EquityOpenMinute           = 9*60 + 30
	HotStartMinute             = 4 * 60
	HotLeadTime                = 30 * time.Minute
	HotSnapshotDelay           = 15 * time.Minute
	HotMinPreviousClose        = 2.0
	HotMinPreviousDollarVolume = 20_000_000.0
	HotMinGapPercent           = 3.0
	HotLeaseMargin             = time.Minute
	HotMaxSymbols              = 12
	HotRetentionDays           = 3
	HotListTTL                 = HotRetentionDays * 24 * time.Hour
)
