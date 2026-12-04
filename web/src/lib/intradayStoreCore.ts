import type { Quote, QuoteSnapshot, SparkPoint, SparkSeries, SparkSnapshot } from './api';

export const INTRADAY_REFRESH_MS = 150_000;
export const QUOTE_REFRESH_MS = 12 * 60 * 60 * 1000;
export const SPARK_BATCH_SIZE = 20;
// Symbols the store fetches; 观察仓 validates its form and migration 025 its table against the same pattern.
export const INTRADAY_SYMBOL = /^[A-Z0-9^][A-Z0-9.^=!-]{0,23}$/;
const QUOTE_BATCH_SIZE = 50;
const RETRY_DELAYS_MS = [15_000, 30_000, 60_000];

type Bar = { t: number; v: number | null };

export interface IntradayItem {
  points: SparkPoint[];
  slotCount: number;
  source: 'intraday' | 'month' | 'none';
  price: number | null;
  priceAsOf: number | null;
  change: number | null;
  changePct: number | null;
  previousClose: number | null;
  // previousClose and price come from a spark answer, not the 12-hour quote snapshot.
  sparkPriced: boolean;
  quote: Quote | null;
  quoteError: boolean;
  pending: boolean;
  stale: boolean;
}

interface Entry {
  livePrice: number | null;
  bars: Bar[];
  month: Bar[];
  previousClose: number | null;
  quote: Quote | null;
  quoteError: boolean;
  pending: boolean;
  stale: boolean;
}

export interface IntradayFetchers {
  spark: (symbols: string[], range: '1d' | '1mo') => Promise<SparkSnapshot>;
  quotes: (symbols: string[]) => Promise<QuoteSnapshot>;
  now?: () => number;
  visible?: () => boolean;
}

const emptyItem: IntradayItem = Object.freeze({
  points: [], slotCount: 0, source: 'none', price: null, priceAsOf: null, change: null, changePct: null,
  previousClose: null, sparkPriced: false, quote: null, quoteError: false, pending: true, stale: false,
});

const chunks = (symbols: string[], size: number) =>
  Array.from({ length: Math.ceil(symbols.length / size) }, (_, index) => symbols.slice(index * size, (index + 1) * size));

function sparkKey(symbol: string): string {
  return /^[A-Z]+\.[A-Z]$/.test(symbol) ? symbol.replace('.', '-') : symbol;
}

function finitePositive(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : null;
}

function sameBars(a: Bar[], b: Bar[]): boolean {
  return a.length === b.length && a.every((bar, index) => bar.t === b[index].t && bar.v === b[index].v);
}

export function mergeIntradayBars(previous: Bar[], series: SparkSeries): Bar[] {
  if (!Array.isArray(series.timestamp) || !Array.isArray(series.close)) return previous;
  const incoming = new Map<number, number | null>();
  let earliest = Infinity;
  for (let index = 0; index < Math.min(series.timestamp.length, series.close.length); index++) {
    const t = series.timestamp[index];
    if (!Number.isFinite(t)) continue;
    earliest = Math.min(earliest, t);
    const close = series.close[index];
    if (typeof close === 'number' && Number.isFinite(close) && close > 0) incoming.set(t, close);
    else if (!incoming.has(t)) incoming.set(t, null);
  }
  if (!Number.isFinite(earliest)) return previous;
  const merged = new Map(previous.filter(bar => bar.t >= earliest).map(bar => [bar.t, bar.v]));
  for (const [t, v] of incoming) if (v !== null || !merged.has(t)) merged.set(t, v);
  const next = [...merged].sort((a, b) => a[0] - b[0]).map(([t, v]) => ({ t, v }));
  return sameBars(previous, next) ? previous : next;
}

function sameQuote(a: Quote | null, b: Quote | null): boolean {
  return a === b || Boolean(a && b && a.price === b.price && a.prevClose === b.prevClose &&
    a.changePct === b.changePct && a.stale === b.stale && a.asOf === b.asOf && a.fetchedAt === b.fetchedAt);
}

function itemFrom(entry: Entry, previous?: IntradayItem): IntradayItem {
  const intradayCount = entry.bars.filter(bar => bar.v !== null).length;
  const monthCount = entry.month.filter(bar => bar.v !== null).length;
  const bars = intradayCount > 1 ? entry.bars : entry.month;
  const source = intradayCount > 1 ? 'intraday' : monthCount > 1 ? 'month' : 'none';
  const lastBar = [...entry.bars].reverse().find(bar => bar.v !== null);
  const latest = entry.pending ? undefined : lastBar ? entry.livePrice ?? lastBar.v : undefined;
  const prev = entry.previousClose;
  const usingSpark = latest != null && prev != null;
  const price = usingSpark ? latest : finitePositive(entry.quote?.price);
  const previousClose = usingSpark ? prev : finitePositive(entry.quote?.prevClose);
  const quoteAsOf = entry.quote?.asOf ? Date.parse(entry.quote.asOf) : NaN;
  // The timestamp belongs to the source of this price. Fetch times and other series cannot date it.
  const priceAsOf = usingSpark
    ? entry.livePrice == null && lastBar ? lastBar.t * 1000 : null
    : price != null && Number.isFinite(quoteAsOf) ? quoteAsOf : null;
  const change = price != null && previousClose != null ? price - previousClose : null;
  const changePct = change != null && previousClose != null ? (change / previousClose) * 100 : null;
  const stale = usingSpark ? entry.stale : entry.quote ? Boolean(entry.quote.stale) : entry.stale;
  const points = source === 'none' ? [] : bars.flatMap((bar, i) => bar.v === null ? [] : [{
    i, v: usingSpark && source === 'intraday' && bar === lastBar ? latest! : bar.v,
  }]);
  const slotCount = source === 'none' ? 0 : bars.length;
  if (previous && previous.source === source && previous.price === price && previous.priceAsOf === priceAsOf &&
    previous.change === change && previous.changePct === changePct && previous.previousClose === previousClose && previous.sparkPriced === usingSpark &&
    previous.pending === entry.pending && previous.stale === stale && previous.quoteError === entry.quoteError &&
    sameQuote(previous.quote, entry.quote) &&
    previous.slotCount === slotCount && previous.points.length === points.length &&
    previous.points.every((point, i) => point.i === points[i].i && point.v === points[i].v)) return previous;
  return { points, slotCount, source, price, priceAsOf, change, changePct, previousClose, sparkPriced: usingSpark, quote: entry.quote, quoteError: entry.quoteError,
    pending: entry.pending, stale };
}

function initialEntry(): Entry {
  return { livePrice: null, bars: [], month: [], previousClose: null, quote: null, quoteError: false, pending: true, stale: false };
}

export class IntradayStore {
  private readonly fetchers: IntradayFetchers;
  private readonly entries = new Map<string, Entry>();
  private snapshot: ReadonlyMap<string, IntradayItem> = new Map();
  private refreshTime: number | null = null;
  private readonly subscribers = new Map<number, string[]>();
  private readonly listeners = new Set<() => void>();
  private readonly sparkFetched = new Map<string, number>();
  private readonly quoteFetched = new Map<string, number>();
  private readonly monthFetched = new Set<string>();
  private token = 0;
  private timer: ReturnType<typeof setInterval> | null = null;
  private scheduled = false;
  private inFlight = false;
  private refreshAgain = false;
  private failures = 0;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(fetchers: IntradayFetchers) { this.fetchers = fetchers; }

  getSnapshot = (): ReadonlyMap<string, IntradayItem> => this.snapshot;
  getRefreshTime = (): number | null => this.refreshTime;
  get = (symbol: string): IntradayItem => this.snapshot.get(symbol) || emptyItem;
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  setLivePrice(symbol: string, price: number | null): void {
    if (price !== null && finitePositive(price) === null) return;
    this.update(symbol, entry => ({ ...entry, livePrice: price }));
  }

  retryQuotes(symbols: readonly string[]): void {
    symbols.forEach(symbol => this.quoteFetched.delete(symbol));
    this.schedule();
  }

  register(symbols: readonly string[]): () => void {
    const list = [...new Set(symbols.filter(symbol => INTRADAY_SYMBOL.test(symbol)))];
    const token = ++this.token;
    this.subscribers.set(token, list);
    if (this.timer === null) this.timer = setInterval(() => {
      if (this.fetchers.visible?.() !== false) void this.refresh();
    }, INTRADAY_REFRESH_MS);
    this.schedule();
    return () => {
      this.subscribers.delete(token);
      if (!this.subscribers.size && this.timer !== null) { clearInterval(this.timer); this.timer = null; }
      if (!this.subscribers.size && this.retryTimer !== null) { clearTimeout(this.retryTimer); this.retryTimer = null; }
    };
  }

  private activeSymbols(): string[] {
    return [...new Set([...this.subscribers.values()].flat())];
  }

  private schedule(): void {
    if (this.scheduled) return;
    this.scheduled = true;
    queueMicrotask(() => { this.scheduled = false; void this.refresh(); });
  }

  // A failed batch must not keep its fetch stamp, or the tape stays blank until the stamp expires.
  // After the backoff steps run out, the regular interval tick takes over.
  private failed(stamps: Map<string, number>, batch: string[]): void {
    batch.forEach(symbol => stamps.delete(symbol));
    const delay = RETRY_DELAYS_MS[this.failures];
    if (delay === undefined || this.retryTimer !== null) return;
    this.failures++;
    this.retryTimer = setTimeout(() => { this.retryTimer = null; this.schedule(); }, delay);
  }

  private update(symbol: string, change: (entry: Entry) => Entry): void {
    const previousEntry = this.entries.get(symbol) || initialEntry();
    const nextEntry = change(previousEntry);
    const previousItem = this.snapshot.get(symbol);
    const nextItem = itemFrom(nextEntry, previousItem);
    this.entries.set(symbol, nextEntry);
    if (nextItem === previousItem) return;
    const snapshot = new Map(this.snapshot);
    snapshot.set(symbol, nextItem);
    this.snapshot = snapshot;
    this.listeners.forEach(listener => listener());
  }

  async refresh(): Promise<void> {
    const active = this.activeSymbols();
    if (!active.length || this.fetchers.visible?.() === false) return;
    const now = this.fetchers.now?.() ?? Date.now();
    if (this.refreshTime !== now) {
      this.refreshTime = now;
      this.listeners.forEach(listener => listener());
    }
    if (this.inFlight) { this.refreshAgain = true; return; }
    this.inFlight = true;
    const sparkDue = active.filter(symbol => now - (this.sparkFetched.get(symbol) ?? -Infinity) >= INTRADAY_REFRESH_MS);
    const quoteDue = active.filter(symbol => now - (this.quoteFetched.get(symbol) ?? -Infinity) >= QUOTE_REFRESH_MS);
    const monthDue = active.filter(symbol => !this.monthFetched.has(symbol));
    sparkDue.forEach(symbol => this.sparkFetched.set(symbol, now));
    quoteDue.forEach(symbol => this.quoteFetched.set(symbol, now));
    monthDue.forEach(symbol => this.monthFetched.add(symbol));
    try {
      await Promise.all([
        ...chunks(sparkDue, SPARK_BATCH_SIZE).map(async batch => {
          try {
            const data = await this.fetchers.spark(batch, '1d');
            this.failures = 0;
            batch.forEach(symbol => {
              const key = sparkKey(symbol);
              const series = data[symbol] || data[key];
              const pending = data._snapshot?.pending?.includes(key) || !series || !('close' in series);
              this.update(symbol, entry => ({ ...entry,
                bars: !pending ? mergeIntradayBars(entry.bars, series as SparkSeries) : entry.bars,
                previousClose: !pending ? finitePositive((series as SparkSeries).previousClose) : entry.previousClose,
                pending: Boolean(pending), stale: typeof (series as SparkSeries | undefined)?.stale === 'boolean' ? (series as SparkSeries).stale! : Boolean(data._snapshot?.stale),
              }));
            });
          } catch {
            this.failed(this.sparkFetched, batch);
            // Only bars already on screen can be stale; a symbol that never loaded stays pending.
            batch.forEach(symbol => this.update(symbol, entry => ({ ...entry, stale: entry.bars.length > 0 })));
          }
        }),
        ...chunks(quoteDue, QUOTE_BATCH_SIZE).map(async batch => {
          try {
            const data = await this.fetchers.quotes(batch);
            batch.forEach(symbol => {
              // The server has no snapshot yet: ask on the next tick, not in 12 hours.
              if (data.pending?.includes(symbol)) this.quoteFetched.delete(symbol);
              const quote = data.quotes[symbol];
              this.update(symbol, entry => ({ ...entry, quote: quote || entry.quote, quoteError: false }));
            });
          } catch {
            this.failed(this.quoteFetched, batch);
            batch.forEach(symbol => this.update(symbol, entry => ({ ...entry, quoteError: true })));
          }
        }),
        ...chunks(monthDue, SPARK_BATCH_SIZE).map(async batch => {
          try {
            const data = await this.fetchers.spark(batch, '1mo');
            batch.forEach(symbol => {
              const series = data[symbol] || data[sparkKey(symbol)];
              if (series && 'close' in series)
                this.update(symbol, entry => ({ ...entry, month: mergeIntradayBars(entry.month, series) }));
              // Still pending on the server: ask on the next tick, unless an intraday sparkline already draws the row.
              else if ((this.entries.get(symbol)?.bars.filter(bar => bar.v !== null).length ?? 0) < 2) this.monthFetched.delete(symbol);
            });
          } catch { batch.forEach(symbol => this.monthFetched.delete(symbol)); }
        }),
      ]);
    } finally {
      this.inFlight = false;
      if (this.refreshAgain) { this.refreshAgain = false; this.schedule(); }
    }
  }
}
