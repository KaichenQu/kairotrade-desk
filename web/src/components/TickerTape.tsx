import { memo, useEffect, useLayoutEffect, useRef, useState, type CSSProperties } from 'react';
import { useNavigate } from 'react-router-dom';
import { LIVE_BACKOFF, createLiveEventSource } from '../lib/api';
import { apiJSON } from '../lib/apiOrigin';
import { setIntradayLivePrice, useIntradaySparks } from '../lib/useIntradaySparks';
import { normalizeChartBar } from '../lib/chartData';
import { getLang, ui } from '../i18n';
import { KEYS, physicalKey, readJSON } from '../lib/storage';
import { useAccountAccess } from '../lib/accountAccess';
import { loadUserWatchlist } from '../lib/supabaseHelpers';
import CompanyLogo from './CompanyLogo';
import { COMPANY_LOGOS } from '../lib/companyLogos';
import '../styles/ticker-tape.css';

const INDEX_ITEMS = [
  { symbol: 'SPY', quoteKey: 'SPY' },
  { symbol: 'QQQ', quoteKey: 'QQQ' },
  { symbol: 'DIA', quoteKey: 'DIA' },
  { symbol: 'MES', quoteKey: 'MES=F' },
  { symbol: 'MNQ', quoteKey: 'MNQ=F' },
];

type HotResponse = { date?: string; symbols?: { symbol: string }[] };
const hotRetryDelays = [60_000, 300_000, 900_000];
const nyClock = new Intl.DateTimeFormat('en-CA', {
  timeZone: 'America/New_York', year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
});
function nyDate(now = Date.now()) {
  const parts = Object.fromEntries(nyClock.formatToParts(new Date(now)).map(part => [part.type, part.value]));
  return `${parts.year}-${parts.month}-${parts.day}`;
}
function nextWeekday(day: string, step: number) {
  const date = new Date(`${day}T12:00:00Z`);
  do { date.setUTCDate(date.getUTCDate() + step); } while ([0, 6].includes(date.getUTCDay()));
  return date.toISOString().slice(0, 10);
}
function nyRefreshAt(day: string, minute: number) {
  const guess = Date.parse(`${day}T09:${minute.toString().padStart(2, '0')}:00Z`);
  const parts = Object.fromEntries(nyClock.formatToParts(new Date(guess)).map(part => [part.type, part.value]));
  const local = Date.parse(`${parts.year}-${parts.month}-${parts.day}T${parts.hour}:${parts.minute}:${parts.second}Z`);
  return guess + (guess - local);
}

function favorites(stored: unknown = readJSON(KEYS.watchlistFavs, [])): string[] {
  if (!Array.isArray(stored)) return [];
  return [...new Set(stored.filter((value): value is string => typeof value === 'string')
    .map(value => value.split(':').pop()?.toUpperCase() || '')
    .filter(value => /^[A-Z0-9^][A-Z0-9.^=!-]{0,23}$/.test(value)))].slice(0, 30);
}

const formatPrice = (value: number) => value.toLocaleString(ui('zh-CN', 'en-US'), { minimumFractionDigits: 2, maximumFractionDigits: 2 });

// Symbol, last price and signed change; a real logo only where one ships, never a letter badge.
const TapeItem = memo(function TapeItem({ symbol, price, change }: { symbol: string; price: number | null; change: number | null }) {
  const valid = change != null && Number.isFinite(change);
  const direction = valid ? change > 0 ? 'up' : change < 0 ? 'down' : 'flat' : 'missing';
  return <span className="ticker-tape-item" data-symbol={symbol}>
    {COMPANY_LOGOS.has(symbol) && <CompanyLogo symbol={symbol} />}
    <span className="ticker-tape-symbol">{symbol}</span>
    <span className="ticker-tape-price">{price != null && Number.isFinite(price) ? formatPrice(price) : '—'}</span>
    <span className={`ticker-tape-change is-${direction}`}>
      {valid ? `${change > 0 ? '+' : change < 0 ? '−' : ''}${Math.abs(change).toFixed(2)}%` : '—'}
    </span>
  </span>;
});

export default function TickerTape() {
  const navigate = useNavigate();
  const [saved, setSaved] = useState(favorites);
  const [hot, setHot] = useState<string[]>([]);
  const hotRequest = useRef({
    pending: null as Promise<HotResponse> | null, started: false, servedDate: '',
    refreshDay: '', refreshCount: 0, retryDay: '', retries: 0, retryAt: 0,
    dueDay: '', dueSlot: 0, dueAt: 0,
  });
  const [cycleWidth, setCycleWidth] = useState(0);
  const [viewportWidth, setViewportWidth] = useState(0);
  const cycle = useRef<HTMLDivElement>(null);
  const track = useRef<HTMLDivElement>(null);
  const viewport = useRef<HTMLDivElement>(null);
  const ownerKey = physicalKey(KEYS.watchlistFavs);
  const { authenticated, preview } = useAccountAccess();
  const seen = new Set(INDEX_ITEMS.flatMap(item => [item.symbol, item.quoteKey]));
  const hotSymbols = hot.filter(symbol => !seen.has(symbol) && Boolean(seen.add(symbol)));
  const savedSymbols = saved.filter(symbol => !seen.has(symbol) && Boolean(seen.add(symbol)));
  const market = useIntradaySparks([...INDEX_ITEMS.map(item => item.quoteKey), ...hotSymbols, ...savedSymbols]);

  useEffect(() => {
    let active = true;
    let timer: number | undefined;
    let observed: Promise<HotResponse> | null = null;
    const state = hotRequest.current;
    const schedule = () => {
      window.clearTimeout(timer);
      if (!active || state.pending) return;
      const today = nyDate();
      if (state.retryDay !== today) { state.retryDay = today; state.retries = 0; state.retryAt = 0; }
      let day = today;
      let slot = state.refreshDay === today ? state.refreshCount : 0;
      const weekend = [0, 6].includes(new Date(`${today}T12:00:00Z`).getUTCDay());
      const tradingDay = weekend ? nextWeekday(today, -1) : today;
      if (weekend || state.servedDate >= tradingDay || slot >= 2) {
        day = nextWeekday(today, 1);
        slot = 0;
      }
      if (state.dueDay !== day || state.dueSlot !== slot) {
        state.dueDay = day;
        state.dueSlot = slot;
        state.dueAt = nyRefreshAt(day, slot === 0 ? 6 : 21) + Math.random() * 90_000;
      }
      const at = Math.min(state.retryAt || Infinity, state.dueAt);
      timer = window.setTimeout(() => { void load(); }, Math.max(0, at - Date.now()));
    };
    const load = async () => {
      if (!active) return;
      window.clearTimeout(timer);
      const today = nyDate();
      if (state.retryDay !== today) { state.retryDay = today; state.retries = 0; state.retryAt = 0; }
      if (!state.pending) {
        if (state.dueDay === today && Date.now() >= state.dueAt) {
          state.refreshDay = today;
          state.refreshCount = state.dueSlot + 1;
        }
        state.retryAt = 0;
        const init: RequestInit = state.started ? { cache: 'no-cache' } : {};
        state.started = true;
        state.pending = apiJSON('/api/hot', init, { signIn: false });
      }
      // StrictMode reuses the request; each live effect observes it only once.
      const pending = state.pending;
      if (observed === pending) return;
      observed = pending;
      try {
        const result = await pending;
        if (!active) return;
        state.servedDate = typeof result.date === 'string' ? result.date : '';
        if (Array.isArray(result.symbols)) {
          const symbols = favorites(result.symbols.map(item => item?.symbol)).slice(0, 12);
          if (symbols.length || state.servedDate) setHot(symbols);
        }
      } catch {
        if (!active) return;
        const day = nyDate();
        if (state.retryDay !== day) { state.retryDay = day; state.retries = 0; }
        const delay = hotRetryDelays[state.retries];
        if (delay !== undefined) { state.retries++; state.retryAt = Date.now() + delay; }
      } finally {
        if (active) { state.pending = null; observed = null; schedule(); }
      }
    };
    const visible = () => {
      if (document.hidden) return;
      if (state.pending) return;
      if (Date.now() >= Math.min(state.retryAt || Infinity, state.dueAt)) void load();
      else schedule();
    };
    void load();
    document.addEventListener('visibilitychange', visible);
    return () => { active = false; window.clearTimeout(timer); document.removeEventListener('visibilitychange', visible); };
  }, []);

  useEffect(() => {
    const refresh = (event: Event) => {
      if (event instanceof StorageEvent && event.key !== ownerKey && event.key !== null) return;
      if (event instanceof CustomEvent && event.detail !== ownerKey) return;
      setSaved(favorites());
    };
    window.addEventListener('storage', refresh);
    window.addEventListener('kairo-watchlist-change', refresh);
    return () => {
      window.removeEventListener('storage', refresh);
      window.removeEventListener('kairo-watchlist-change', refresh);
    };
  }, [ownerKey]);

  useEffect(() => {
    setSaved(favorites());
    if (!authenticated) return;
    let active = true;
    let revised = false;
    const changed = () => { revised = true; };
    window.addEventListener('kairo-watchlist-change', changed);
    void loadUserWatchlist().then(result => {
      if (active && !revised && !result.error && physicalKey(KEYS.watchlistFavs) === ownerKey)
        setSaved(favorites([...result.favorites]));
    });
    return () => { active = false; window.removeEventListener('kairo-watchlist-change', changed); };
  }, [ownerKey, authenticated]);

  const lang = getLang();
  useEffect(() => {
    if (!authenticated && !preview) {
      INDEX_ITEMS.forEach(item => { if (item.symbol === 'MES' || item.symbol === 'MNQ') setIntradayLivePrice(item.quoteKey, null); });
      return;
    }
    let active = true;
    const streams = INDEX_ITEMS.filter(item => item.symbol === 'MES' || item.symbol === 'MNQ').map(item => {
      let source: EventSource | null = null;
      let retry: number | null = null;
      let connecting = false;
      let attempts = 0;
      const scheduleRetry = () => {
        const delay = LIVE_BACKOFF[attempts++];
        if (delay === undefined || !active || document.hidden) return;
        retry = window.setTimeout(() => { retry = null; void connect(); }, delay);
      };
      const clearLive = () => setIntradayLivePrice(item.quoteKey, null);
      const connect = async () => {
        if (!active || document.hidden || connecting || source) return;
        connecting = true;
        try {
          const next = await createLiveEventSource(`${item.symbol}1!`, 'CME_MINI', '1m');
          if (!active || document.hidden) { next.close(); return; }
          source = next;
          let receivedBar = false;
          next.addEventListener('bar', event => {
            if (!active || source !== next) return;
            try {
              const bar = normalizeChartBar(JSON.parse((event as MessageEvent).data));
              if (bar && bar.close > 0) {
                if (!receivedBar) { attempts = 0; receivedBar = true; }
                setIntradayLivePrice(item.quoteKey, bar.close);
              }
            } catch { /* Ignore malformed stream frames. */ }
          });
          next.onerror = () => {
            if (source !== next) return;
            next.close();
            source = null;
            clearLive();
            scheduleRetry();
          };
        } catch {
          scheduleRetry();
        } finally {
          connecting = false;
        }
      };
      const visible = () => {
        if (document.hidden) {
          source?.close();
          source = null;
          clearLive();
          if (retry !== null) window.clearTimeout(retry);
          retry = null;
        } else if (!source) {
          attempts = 0;
          if (retry !== null) window.clearTimeout(retry);
          retry = null;
          void connect();
        }
      };
      document.addEventListener('visibilitychange', visible);
      void connect();
      return () => {
        document.removeEventListener('visibilitychange', visible);
        source?.close();
        clearLive();
        if (retry !== null) window.clearTimeout(retry);
      };
    });
    return () => { active = false; streams.forEach(stop => stop()); };
  }, [authenticated, preview, lang]);

  useLayoutEffect(() => {
    if (!cycle.current) return;
    const measure = () => {
      setCycleWidth(cycle.current?.getBoundingClientRect().width || 0);
      setViewportWidth(viewport.current?.clientWidth || 0);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(cycle.current);
    if (viewport.current) observer.observe(viewport.current);
    return () => observer.disconnect();
  }, [hot, saved]);

  const changeFor = (key: string): number | null => market.get(key)?.changePct ?? null;
  const priceFor = (key: string): number | null => market.get(key)?.price ?? null;
  const renderCycle = (duplicate: boolean) => <div className="ticker-tape-cycle" ref={duplicate ? undefined : cycle}
    style={{ minWidth: viewportWidth }} aria-hidden={duplicate ? true : undefined}>
    <div className="ticker-tape-segment">
      {INDEX_ITEMS.map(item => <TapeItem key={item.symbol} symbol={item.symbol} price={priceFor(item.quoteKey)} change={changeFor(item.quoteKey)} />)}
    </div>
    {hotSymbols.length > 0 && <div className="ticker-tape-segment">
      {hotSymbols.map(symbol => <TapeItem key={symbol} symbol={symbol} price={priceFor(symbol)} change={changeFor(symbol)} />)}
    </div>}
    {savedSymbols.length > 0 && <div className="ticker-tape-segment">
      <span className="ticker-tape-label">{ui('自选', 'Watchlist')}</span>
      {savedSymbols.map(symbol => <TapeItem key={symbol} symbol={symbol} price={priceFor(symbol)} change={changeFor(symbol)} />)}
    </div>}
  </div>;

  // The leading label stays outside the moving track, so it is never carried under the edge fade.
  return <section className="ticker-tape" aria-label={ui('行情跑马灯', 'Market ticker')}>
    <span className="ticker-tape-label">{ui('指数', 'Indices')}</span>
    <div className="ticker-tape-viewport" ref={viewport} tabIndex={0} role="group"
      aria-label={ui('行情滚动区域', 'Scrolling market quotes')} data-clip-ok="x"
      onFocus={event => {
        if (!event.currentTarget.matches(':focus-visible') || !track.current) return;
        // Snapshot pixels before the compositor acknowledges CSS pause. Layout changes
        // and new quotes cannot move this transform while keyboard focus is held.
        track.current.style.setProperty('transform', getComputedStyle(track.current).transform, 'important');
      }}
      onPointerDown={() => track.current?.style.removeProperty('transform')}
      onClick={event => {
        // One handler for both cycles: the copy stays out of the Tab order, and keyboard users reach a symbol through search.
        const symbol = (event.target as Element).closest<HTMLElement>('[data-symbol]')?.dataset.symbol;
        if (symbol) navigate(`/desk?symbol=${encodeURIComponent(symbol)}`);
      }}
      onBlur={() => track.current?.style.removeProperty('transform')}>
      <div className="ticker-tape-track" ref={track} style={{
        '--tape-distance': `${cycleWidth}px`,
        '--tape-duration': `${Math.max(12, cycleWidth / 55)}s`,
      } as CSSProperties}>
        {renderCycle(false)}
        {renderCycle(true)}
      </div>
    </div>
  </section>;
}
