export type MarketId = 'us' | 'cn';

export const MARKETS = {
  us: { currency: 'USD', timezone: 'America/New_York', exchanges: ['NYSE', 'NASDAQ', 'AMEX'], heatmapAvailable: true },
  cn: { currency: 'CNY', timezone: 'Asia/Shanghai', exchanges: ['SSE', 'SZSE'], heatmapAvailable: false },
} as const;
