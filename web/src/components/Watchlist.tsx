import { useState, useMemo, useEffect, useLayoutEffect, useCallback, useRef, useSyncExternalStore, type ReactNode } from 'react';
import { useOverlayActive } from './ui/OverlayPresence';
import { loadUserWatchlist, syncWatchlistItem } from '../lib/supabaseHelpers';
import { accountAccess } from '../lib/accountAccess';
import { KEYS, dropLegacy, physicalKey, storageArea } from '../lib/storage';
import { fetchQuoteSnapshot, loadPicks, Quote } from '../lib/api';
import { retryIntradayQuotes, useIntradaySparks, type IntradayItem } from '../lib/useIntradaySparks';
import { useVisibleInterval } from '../lib/useVisibleInterval';
import { ui } from '../i18n';
import { DESK_FUTURES, formatUsd, futuresContract } from '../lib/futuresContracts';
import { Search, Star } from 'lucide-react';
import Drawer from './ui/Drawer';
import { Button } from './ui/button';
import StateLine from './ui/StateLine';
import CompanyLogo from './CompanyLogo';
import { SECTORS, US_EXCHANGES, tileExchange } from '../lib/sectors';
import '../styles/watchlist.css';

// Remote favourite writes in flight, keyed by account storage key and symbol key. Module scope, so closing and reopening the drawer cannot start a second write for the same key.
const pendingWrites = new Set<string>();
const pendingKey = (storageKey: string, key: string) => `${storageKey} ${key}`;
const pendingListeners = new Set<() => void>();
let pendingSnapshot: ReadonlySet<string> = new Set();
function setPendingWrite(key: string, inFlight: boolean) {
  if (inFlight) pendingWrites.add(key); else pendingWrites.delete(key);
  pendingSnapshot = new Set(pendingWrites);
  pendingListeners.forEach(listener => listener());
}
function subscribePendingWrites(listener: () => void) {
  pendingListeners.add(listener);
  return () => { pendingListeners.delete(listener); };
}

const QUOTE_CAP = 30; // Keep intraday subscriptions bounded; other tiles use scheduled quote snapshots.

// Quote order: favourites, then futures, then sector symbols, so the cap cuts the sectors first.
const SECTOR_SYMBOLS = Object.values(SECTORS).flatMap(list => list.split(',').map(x => x.split(':')[1]).filter(Boolean));

interface WatchlistStock {
  s: string;
  e: string;
}

interface WatchlistProps {
  header?: ReactNode;
  onClose: () => void;
  activeKey: string;
  currentInterval: string;
  onSelect: (sym: string, exch: string, interval: string, source: HTMLButtonElement) => void;
}

export function loadFavsFromStorage(storageKey: string): Set<string> {
  try {
    dropLegacy(KEYS.watchlistFavs);
    const raw = storageArea(KEYS.watchlistFavs.area).getItem(storageKey);
    return new Set(raw ? JSON.parse(raw) : []);
  } catch {
    return new Set();
  }
}

function saveFavsToStorage(storageKey: string, favs: Set<string>) {
  try {
    if (physicalKey(KEYS.watchlistFavs) === storageKey) {
      storageArea(KEYS.watchlistFavs.area).setItem(storageKey, JSON.stringify([...favs]));
      queueMicrotask(() => {
        if (physicalKey(KEYS.watchlistFavs) === storageKey)
          window.dispatchEvent(new CustomEvent('kairo-watchlist-change', { detail: storageKey }));
      });
    }
  } catch {}
}

const SvgPlus = () => (
  <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round">
    <line x1="8" y1="2" x2="8" y2="14" />
    <line x1="2" y1="8" x2="14" y2="8" />
  </svg>
);

const SvgSparkle = () => (
  <svg aria-hidden="true" width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinejoin="round">
    <path d="M8 1.5 L9.3 6 L13.5 7.3 L9.3 8.6 L8 13 L6.7 8.6 L2.5 7.3 L6.7 6 Z" />
  </svg>
);

// One reading of a quote for a watchlist row and the desk header: the store's price when it has one, else the snapshot quote.
// A live chart price replaces it, measured against the store's previous close.
export function quoteOf(item: IntradayItem | undefined, fallback?: Quote, live?: number) {
  if (live !== undefined) {
    // Only a current spark answer dates the previous close; the quote snapshot's can be two sessions old for a future.
    const previous = item?.sparkPriced && !item.stale ? item.previousClose : null;
    const change = previous != null ? live - previous : null;
    return { price: live, change, changePct: change != null && previous ? (change / previous) * 100 : null, stale: false, asOf: undefined };
  }
  const stored = item?.price != null;
  const price = item?.price ?? fallback?.price ?? null;
  const changePct = stored ? item!.changePct : fallback?.changePct ?? null;
  const change = stored ? item!.change : fallback && price != null ? price - fallback.prevClose : null;
  const stale = price != null && Boolean(stored ? item!.stale : fallback?.stale);
  const quote = stored ? item!.quote : fallback;
  const asOf = stored && item!.source === 'intraday' && !item!.pending ? undefined : quote?.asOf;
  return { price, change, changePct, stale, asOf };
}

// The symbol the quote store keys for a chart instrument: a desk future's quote ticker or a US listing; null otherwise.
export function quoteSymbolFor(symbol: string, exchange: string): string | null {
  const future = Object.values(DESK_FUTURES).find(item => item.s === symbol && item.e === exchange);
  return future ? future.q : !symbol.endsWith('!') && US_EXCHANGES.includes(exchange) ? symbol : null;
}

// Quotes for a symbol list: intraday sparks for the first QUOTE_CAP symbols, scheduled snapshots for the rest.
// The drawer and the desk's watchlist column share it, so both read the same store and batches.
// The charted symbol (active) joins the intraday set past the cap, so its row and the desk header read one store entry.
export function useWatchlistQuotes(allSymbols: readonly string[], active: string | null = null) {
  // Keyed on the pinned symbol, not on active: a pick inside the cap keeps the same list, so past-cap quotes are not refetched.
  const pinned = active && allSymbols.indexOf(active) >= QUOTE_CAP ? active : null;
  const marketSymbols = useMemo(() => pinned ? [...allSymbols.slice(0, QUOTE_CAP), pinned] : allSymbols.slice(0, QUOTE_CAP), [allSymbols, pinned]);
  const snapshotSymbols = useMemo(() => allSymbols.filter(symbol => !marketSymbols.includes(symbol)), [allSymbols, marketSymbols]);
  const market = useIntradaySparks(marketSymbols);
  const [tileQuotes, setTileQuotes] = useState<Record<string, Quote>>({});
  const [snapshotFailed, setSnapshotFailed] = useState(false);
  const refreshSnapshots = useRef<() => void>(() => {});
  useEffect(() => {
    let active = true;
    let inFlight = false;
    const refresh = async () => {
      if (document.hidden || inFlight) return;
      inFlight = true;
      const batches = Array.from({ length: Math.ceil(snapshotSymbols.length / 50) }, (_, i) => snapshotSymbols.slice(i * 50, (i + 1) * 50));
      const results = await Promise.allSettled(batches.map(async batch => {
        const data = await fetchQuoteSnapshot(batch);
        if (!data.quotes || typeof data.quotes !== 'object' || Array.isArray(data.quotes)) throw new Error('Invalid quote snapshot');
        return data;
      }));
      if (active) {
        setTileQuotes(previous => {
          const next = Object.fromEntries(snapshotSymbols.flatMap(symbol => previous[symbol] ? [[symbol, previous[symbol]]] : []));
          results.forEach((result, i) => {
            if (result.status !== 'fulfilled') {
              for (const symbol of batches[i]) {
                if (next[symbol]) next[symbol] = { ...next[symbol], stale: true };
              }
              return;
            }
            for (const symbol of batches[i]) {
              const quote = result.value.quotes[symbol];
              if (quote) next[symbol] = quote; else delete next[symbol];
            }
          });
          return next;
        });
        setSnapshotFailed(results.some(result => result.status === 'rejected'));
      }
      inFlight = false;
    };
    refreshSnapshots.current = () => { void refresh(); };
    void refresh();
    const visible = () => { if (!document.hidden) void refresh(); };
    document.addEventListener('visibilitychange', visible);
    return () => {
      active = false;
      refreshSnapshots.current = () => {};
      document.removeEventListener('visibilitychange', visible);
    };
  }, [snapshotSymbols]);
  useVisibleInterval(() => refreshSnapshots.current(), 5 * 60 * 1000);
  const quoteFailed = snapshotFailed || marketSymbols.some(symbol => market.get(symbol)?.quoteError);
  const quoteLine = (symbol: string) => {
    const item = marketSymbols.includes(symbol) ? market.get(symbol) : undefined;
    const { price, changePct: pct, stale, asOf } = quoteOf(item, tileQuotes[symbol]);
    const status = stale ? ui('行情已过期', 'Quote stale') + (asOf ? ui(`，报价时间 ${asOf}`, `, quote time ${asOf}`) : '') : '';
    const change = price == null || pct == null ? null : `${pct > 0 ? '+' : ''}${pct.toFixed(2)}%`;
    return {
      change,
      // price and status split text for the desk column, which shows staleness as state rather than a word.
      price: price == null ? '—' : price.toFixed(2),
      stale,
      status,
      text: price == null ? '—' : price.toFixed(2) + (stale ? ui(' 过期', ' Stale') : ''),
      direction: price == null || pct == null || pct === 0 ? '' : pct > 0 ? ' is-up' : ' is-down',
      spoken: price == null ? '' : `${price.toFixed(2)}${change ? `${ui('，', ', ')}${change}` : ''}${status ? ui(`，${status}`, `, ${status}`) : ''}`,
    };
  };
  const retryQuotes = () => { retryIntradayQuotes(marketSymbols); refreshSnapshots.current(); };
  return { quoteLine, quoteFailed, retryQuotes };
}

// The symbol drawer opens from the symbol button or "/"; the Drawer owns Escape, the focus trap and the focus return.
export function useWatchlistDrawer(active: boolean) {
  const [watchlistOpen, setWatchlistOpen] = useState(false);
  const symbolButton = useRef<HTMLButtonElement>(null);
  // Focus the trigger first so the Drawer's single restore path returns there, also when "/" opened it.
  function openWatchlist() {
    symbolButton.current?.focus();
    setWatchlistOpen(true);
  }
  // Install the shortcut in the same commit that makes the chart pane visible.
  useLayoutEffect(() => {
    if (!active) return;
    const openSearch = (event: KeyboardEvent) => {
      const target = event.target;
      if (event.key !== '/' || event.altKey || event.ctrlKey || event.metaKey || document.querySelector('dialog[open]') ||
          (target instanceof HTMLElement && (target.closest('input, textarea, select, [role="dialog"], [aria-modal="true"]') || target.isContentEditable))) return;
      event.preventDefault();
      openWatchlist();
    };
    document.addEventListener('keydown', openSearch);
    return () => document.removeEventListener('keydown', openSearch);
  }, [active]);

  return { watchlistOpen, openWatchlist, symbolButton, closeWatchlist: () => setWatchlistOpen(false) };
}

// The Drawer focuses the symbol field and returns focus to the symbol button.
// A tile saved as NYSE:QBTS and its NASDAQ:QBTS tile are one favourite.
const canonicalFav = (key: string) => { const [e, s] = key.split(':'); return `${tileExchange(s, e) ?? e}:${s}`; };
const tileSelector = '[data-wl-key]';
const reducedMotion = '(prefers-reduced-motion: reduce)';

function tileBox(node: HTMLElement, panel: DOMRect) {
  const box = node.getBoundingClientRect();
  return new DOMRect(box.left - panel.left, box.top - panel.top, box.width, box.height);
}

function useFavoriteMotion(favs: Set<string>) {
  const tilesRef = useRef<HTMLDivElement>(null);
  const leavesRef = useRef<HTMLDivElement>(null);
  const previousTiles = useRef<Map<string, { node: HTMLElement; box: DOMRect }> | null>(null);
  const moving = useRef(new Map<HTMLElement, Animation>());

  // React owns the nested groups, so the kit's direct-child mutation cannot measure this list.
  const captureTiles = useCallback(() => {
    const tiles = tilesRef.current;
    if (!tiles || matchMedia(reducedMotion).matches || !tiles.animate) return;
    const panel = tiles.parentElement!.getBoundingClientRect();
    previousTiles.current = new Map([...tiles.querySelectorAll<HTMLElement>(tileSelector)]
      .map(node => [node.dataset.wlKey!, { node, box: tileBox(node, panel) }]));
  }, []);

  useLayoutEffect(() => {
    const previous = previousTiles.current;
    previousTiles.current = null;
    const tiles = tilesRef.current, leaves = leavesRef.current;
    if (!tiles || !leaves || !previous || matchMedia(reducedMotion).matches) return;

    const motion = moving.current;
    const play = (node: HTMLElement, frames: Keyframe[], timing: KeyframeAnimationOptions, onEnd?: () => void) => {
      const animation = node.animate(frames, timing);
      motion.set(node, animation);
      const finish = () => {
        if (motion.get(node) === animation) motion.delete(node);
        onEnd?.();
      };
      void animation.finished.then(finish, finish);
    };
    const nodes = [...tiles.querySelectorAll<HTMLElement>(tileSelector)];
    const surviving = new Set(nodes.map(node => node.dataset.wlKey!));
    for (const leave of leaves.querySelectorAll<HTMLElement>('[data-wl-leaving]')) {
      if (surviving.has(leave.dataset.wlLeaving!)) motion.get(leave)?.cancel();
    }
    const panel = tiles.parentElement!.getBoundingClientRect();
    const clip = tileBox(tiles, panel);
    const move = { duration: 320, easing: 'cubic-bezier(.65, 0, .35, 1)' };
    for (const node of nodes) motion.get(node)?.cancel();
    const after = nodes.map(node => ({ node, box: tileBox(node, panel) }));

    for (const { node, box } of after) {
      const before = previous.get(node.dataset.wlKey!)?.box;
      if (!before) {
        play(node, [{ opacity: 0, scale: .9 }, { opacity: 1, scale: 1 }], move);
        continue;
      }
      const dx = before.left - box.left, dy = before.top - box.top;
      if (Math.abs(dx) + Math.abs(dy) >= 1)
        play(node, [{ translate: `${dx}px ${dy}px` }, { translate: '0 0' }], move);
    }

    for (const [key, { node, box }] of previous) {
      if (surviving.has(key)) continue;
      motion.get(node)?.cancel();
      if (box.bottom <= clip.top || box.top >= clip.bottom) continue;
      // Keep a paint-only copy in the same scroller and release the real row immediately.
      const leave = document.createElement('div');
      leave.className = 'wl-group wl-leaving';
      leave.dataset.wlLeaving = key;
      leave.inert = true;
      leave.style.left = `${box.left - clip.left + tiles.scrollLeft}px`;
      leave.style.top = `${box.top - clip.top + tiles.scrollTop}px`;
      leave.style.width = `${box.width}px`;
      const grid = document.createElement('div');
      grid.className = 'wl-tiles';
      const copy = node.cloneNode(true) as HTMLElement;
      copy.removeAttribute('data-wl-key');
      copy.style.height = `${box.height}px`;
      grid.append(copy);
      leave.append(grid);
      leaves.append(leave);
      play(leave, [{ opacity: 1 }, { opacity: 0 }], { duration: 120, easing: 'cubic-bezier(.55, 0, 1, .45)' }, () => leave.remove());
    }
  }, [favs]);

  useEffect(() => {
    const media = matchMedia(reducedMotion);
    const cancel = () => { for (const animation of moving.current.values()) animation.cancel(); };
    const onChange = () => { if (media.matches) cancel(); };
    media.addEventListener('change', onChange);
    return () => { media.removeEventListener('change', onChange); cancel(); };
  }, []);

  return { tilesRef, leavesRef, captureTiles };
}

export function Watchlist({ onClose, activeKey, currentInterval, onSelect, header }: WatchlistProps) {
  const overlayActive = useOverlayActive();
  const storageKey = physicalKey(KEYS.watchlistFavs);
  const [search, setSearch] = useState('');
  const [favs, setFavs] = useState<Set<string>>(() => loadFavsFromStorage(storageKey));
  const { tilesRef, leavesRef, captureTiles } = useFavoriteMotion(favs);
  const [showAdd, setShowAdd] = useState(false);
  const [addValue, setAddValue] = useState('');
  const [addError, setAddError] = useState<string | null>(null);
  // A quote still being prepared: the add retries once on its own, shown as loading until it ends.
  const [addWaiting, setAddWaiting] = useState(false);
  const [addLoading, setAddLoading] = useState(false);
  const addRetry = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [aiLoading, setAiLoading] = useState(false);
  const [aiConfirm, setAiConfirm] = useState<string | null>(null);
  const [picksEmpty, setPicksEmpty] = useState(false);
  const [saveFailed, setSaveFailed] = useState(false);
  const allSymbols = useMemo(() => [...new Set([
    ...[...favs].map(key => key.split(':')[1]).filter(Boolean),
    ...Object.values(DESK_FUTURES).map(future => future.q),
    ...SECTOR_SYMBOLS,
  ])], [favs]);
  const [activeExchange, activeSymbol = ''] = activeKey.split(':');
  const { quoteLine, quoteFailed, retryQuotes } = useWatchlistQuotes(allSymbols, quoteSymbolFor(activeSymbol, activeExchange));

  // The save-failed message clears itself; the next favourite action also clears it.
  useEffect(() => {
    if (!saveFailed) return;
    const id = setTimeout(() => setSaveFailed(false), 4000);
    return () => clearTimeout(id);
  }, [saveFailed]);

  useEffect(() => () => { if (addRetry.current) clearTimeout(addRetry.current); setAddWaiting(false); }, [showAdd, addValue, storageKey, overlayActive]);

  // The remote list, including an empty list, is authoritative for signed-in owners.
  useEffect(() => {
    if (!overlayActive || !accountAccess().authenticated) return;
    let active = true;
    loadUserWatchlist().then(result => {
      if (!active || physicalKey(KEYS.watchlistFavs) !== storageKey) return;
      if (result.error) return; // network/auth failure; keep localStorage
      // A key whose write is still in flight keeps its optimistic local state; the write settles it.
      const next = new Set(result.favorites);
      const local = loadFavsFromStorage(storageKey);
      const prefix = pendingKey(storageKey, '');
      pendingWrites.forEach(entry => {
        if (!entry.startsWith(prefix)) return;
        const key = entry.slice(prefix.length);
        if (local.has(key)) next.add(key); else next.delete(key);
      });
      captureTiles();
      setFavs(next);
      saveFavsToStorage(storageKey, next);
    });
    return () => { active = false; };
  }, [storageKey, captureTiles, overlayActive]);

  // AI-add confirmation fades on its own
  useEffect(() => {
    if (!aiConfirm) return;
    const id = setTimeout(() => setAiConfirm(null), 3000);
    return () => clearTimeout(id);
  }, [aiConfirm]);

  // A rejected remote write undoes the optimistic change. It edits the stored copy directly, so a write that fails after the drawer closed still rolls back.
  const rollbackFavs = useCallback((keys: string[], restore: boolean) => {
    if (physicalKey(KEYS.watchlistFavs) !== storageKey) return;
    const next = loadFavsFromStorage(storageKey);
    keys.forEach(k => restore ? next.add(k) : next.delete(k));
    saveFavsToStorage(storageKey, next);
    setSaveFailed(true);
    captureTiles();
    setFavs(next);
  }, [storageKey, captureTiles]);

  // One remote write per key at a time; a click on a key whose write is pending is ignored, so a rollback never races a newer change.
  const busyKeys = useSyncExternalStore(subscribePendingWrites, () => pendingSnapshot);
  const syncFav = useCallback((key: string, action: 'add' | 'remove') => {
    const [exchange, symbol] = key.split(':');
    setPendingWrite(pendingKey(storageKey, key), true);
    syncWatchlistItem(exchange, symbol, action, storageKey)
      .catch(() => rollbackFavs([key], action === 'remove'))
      .finally(() => setPendingWrite(pendingKey(storageKey, key), false));
  }, [storageKey, rollbackFavs]);

  const savedAs = (key: string) => [...favs].filter(k => canonicalFav(k) === canonicalFav(key));
  const toggleFav = (exchange: string, symbol: string, event: React.MouseEvent) => {
    event.stopPropagation();
    if (physicalKey(KEYS.watchlistFavs) !== storageKey) return;
    const key = `${exchange}:${symbol}`;
    if (pendingWrites.has(pendingKey(storageKey, key))) return;
    const saved = savedAs(key);
    const removing = saved.length > 0;
    captureTiles();
    setSaveFailed(false);

    // Optimistic update
    setFavs(prev => {
      const next = new Set(prev);
      removing ? saved.forEach(k => next.delete(k)) : next.add(key);
      saveFavsToStorage(storageKey, next);
      return next;
    });

    (removing ? saved : [key]).forEach(k => syncFav(k, removing ? 'remove' : 'add'));
  };

  // Shared add-only path (dedupes against current favorites) used by both the
  // manual add-symbol row and the AI one-click add.
  const addFavKeys = useCallback((keys: string[]): number => {
    if (physicalKey(KEYS.watchlistFavs) !== storageKey) return 0;
    const newKeys = [...new Set(keys)].filter(k => savedAs(k).length === 0 && !pendingWrites.has(pendingKey(storageKey, k)));
    if (newKeys.length === 0) return 0;
    captureTiles();
    setSaveFailed(false);
    setFavs(prev => {
      const next = new Set(prev);
      newKeys.forEach(k => next.add(k));
      saveFavsToStorage(storageKey, next);
      return next;
    });
    newKeys.forEach(k => syncFav(k, 'add'));
    return newKeys.length;
  }, [favs, storageKey, syncFav, captureTiles]);

  const handleAddSymbol = async () => {
    if (addRetry.current) clearTimeout(addRetry.current);
    addRetry.current = null;
    const raw = addValue.trim().toUpperCase();
    if (!raw) return;
    // A typed EXCH:SYM wins; a bare symbol takes the exchange the quote service resolved for it.
    let exch = '';
    let sym = raw;
    if (raw.includes(':')) {
      const [e, s] = raw.split(':');
      exch = e;
      sym = s;
    }
    if (!sym) return;
    const addQuoted = (quote: Quote) => {
      const ex = exch || quote.exchange;
      if (!ex) {
        setAddError(ui('未能确定交易所，请输入 交易所:代码，例如 NYSE:BA', 'Exchange unknown. Enter EXCHANGE:SYMBOL, for example NYSE:BA'));
        return;
      }
      addFavKeys([`${ex}:${sym}`]);
      setAddValue('');
      setShowAdd(false);
      setAddError(null);
      setAddWaiting(false);
    };
    setAddLoading(true);
    setAddError(null);
    setAddWaiting(false);
    try {
      const result = await fetchQuoteSnapshot([sym]);
      if (result.pending?.includes(sym) && (!result.quotes[sym] || (!exch && !result.quotes[sym].exchange))) {
        setAddWaiting(true);
        addRetry.current = setTimeout(async () => {
          addRetry.current = null;
          if (physicalKey(KEYS.watchlistFavs) !== storageKey) return;
          try {
            const latest = await fetchQuoteSnapshot([sym]);
            if (latest.quotes[sym] && (exch || latest.quotes[sym].exchange || !latest.pending?.includes(sym))) return addQuoted(latest.quotes[sym]);
            setAddError(ui('暂无报价，请稍后再试', 'No quote yet. Try again later'));
          } catch {
            setAddError(ui('验证失败，请重试', 'Validation failed. Try again'));
          }
          setAddWaiting(false);
        }, Math.max(1, Math.min(300, result.retryAfterSeconds || 60)) * 1000);
        return;
      }
      if (!result.quotes[sym]) {
        setAddError(ui('未找到报价', 'No quote found'));
        return;
      }
      addQuoted(result.quotes[sym]);
    } catch {
      setAddError(ui('验证失败，请重试', 'Validation failed. Try again'));
    } finally {
      setAddLoading(false);
    }
  };

  const handleAiAdd = async () => {
    setAiLoading(true);
    setAiConfirm(null);
    try {
      const { picks, date } = await loadPicks();
      if (!Array.isArray(picks) || picks.length === 0) {
        setPicksEmpty(true);
        return;
      }
      // Picks may already come back as "EXCHANGE:TICKER" — only default to
      // NASDAQ when the pick is a bare ticker, or favorites end up corrupted
      // (double-prefixed) when an exchange is already present.
      // A bare pick takes its own exchange field, else the one the quote service resolves; with neither it is skipped.
      const bare = [...new Set(picks.filter(p => !p.exchange && !p.symbol.includes(':')).map(p => p.symbol.toUpperCase()))].slice(0, 50);
      const resolved = bare.length ? (await fetchQuoteSnapshot(bare)).quotes : {};
      const unresolved = new Set<string>();
      const keys = picks.flatMap(p => {
        const sym = p.symbol.toUpperCase();
        if (sym.includes(':')) return [sym];
        const exchange = p.exchange?.toUpperCase() || resolved[sym]?.exchange;
        if (!exchange) { unresolved.add(sym); return []; }
        return [`${exchange}:${sym}`];
      });
      const added = addFavKeys(keys);
      setAiConfirm(unresolved.size
        ? ui(`已加入 ${added} 个标的，${unresolved.size} 个未能确定交易所`, `Added ${added} symbols; ${unresolved.size} skipped, exchange unknown`)
        : date
          ? ui(`${date} 精选，已加入 ${added} 个标的`, `Picks of ${date}: added ${added} symbols`)
          : ui(`已加入 ${added} 个标的`, `Added ${added} symbols`));
    } catch {
      setAiConfirm(ui('精选加载失败', 'Picks unavailable'));
    } finally {
      setAiLoading(false);
    }
  };

  const parseStocks = (str: string): WatchlistStock[] =>
    str.split(',').map(x => {
      const [e, s] = x.trim().split(':');
      return { s, e };
    }).filter(x => x.s && x.e);

  const allGroups = useMemo(() => {
    const result: Record<string, WatchlistStock[]> = {};
    for (const [key, val] of Object.entries(SECTORS)) {
      result[key] = parseStocks(val);
    }
    if (favs.size > 0) {
      result['FAVORITES'] = [...favs].map(key => {
        const [e, s] = key.split(':');
        return { s, e };
      });
    }
    return result;
  }, [favs]);

  const filtered = useMemo(() => {
    const lower = search.toLowerCase();
    const result: Record<string, WatchlistStock[]> = {};
    for (const [group, stocks] of Object.entries(allGroups)) {
      const filt = stocks.filter(st =>
        st.s.toLowerCase().includes(lower) || st.e.toLowerCase().includes(lower)
      );
      if (filt.length > 0) result[group] = filt;
    }
    return result;
  }, [allGroups, search]);

  const groups = search ? filtered : allGroups;
  const groupOrder = ['FAVORITES', ...Object.keys(SECTORS)];
  const sortedGroups = groupOrder.filter(k => groups[k]);
  const sectorNames: Record<string, string> = {
    FAVORITES: ui('自选', 'Favorites'),
    SEMICONDUCTORS: ui('半导体', 'Semiconductors'),
    'AI NETWORKING': ui('AI 网络', 'AI networking'),
    'SOFTWARE & INTERNET': ui('软件与互联网', 'Software & internet'),
    'AI INFRA / DATA CENTER': ui('AI 基建与数据中心', 'AI infrastructure'),
    QUANTUM: ui('量子计算', 'Quantum computing'),
    'SPACE & DEFENSE': ui('航天与国防', 'Space & defense'),
    'FINTECH / CRYPTO': ui('金融科技与加密', 'Fintech & crypto'),
    CONSUMER: ui('消费', 'Consumer'),
    HEALTHCARE: ui('医疗健康', 'Healthcare'),
    'INDUSTRIALS / ENERGY': ui('工业与能源', 'Industrials & energy'),
    'SECTOR ETFS': ui('行业 ETF', 'Sector ETFs'),
  };
  const futures = Object.entries(DESK_FUTURES).filter(([name, future]) =>
    `${name} ${future.s} ${future.e}`.toLowerCase().includes(search.toLowerCase()),
  );

  return (
    <Drawer open onClose={onClose} title={ui('自选列表', 'Watchlist')} initialFocus="#studio-symbol" className="studio-watchlist">
    <div className="watchlist wl-panel">
        {header && <div className="studio-drawer-search">{header}</div>}
        <div className="wl-head">
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={ui('添加标的', 'Add symbol')}
            aria-expanded={showAdd}
            aria-controls="watchlist-add"
            onClick={() => { setShowAdd(v => !v); setAddError(null); }}
          >
            <SvgPlus />
          </Button>
          <Button type="button" variant="outline" size="sm" onClick={handleAiAdd} aria-busy={aiLoading || undefined} disabled={picksEmpty}>
            {!aiLoading && <SvgSparkle />}
            {picksEmpty ? ui('暂无今日精选', 'No picks today') : ui('今日精选', 'Top picks')}
          </Button>
          <div className="wl-search-field">
            <Search size={15} aria-hidden="true" />
            <input
              type="search"
              className="wl-search"
              aria-label={ui('搜索标的', 'Search symbols')}
              placeholder={ui('搜索标的', 'Search symbols')}
              value={search}
              onChange={e => setSearch(e.target.value)}
              // A search field clears itself on Escape and swallows the dialog's cancel; one Escape closes the drawer as elsewhere.
              onKeyDown={event => { if (event.key === 'Escape') { event.preventDefault(); onClose(); } }}
              autoComplete="off"
            />
          </div>
        </div>

        {showAdd && (
          <form id="watchlist-add" className="wl-add-row" onSubmit={event => { event.preventDefault(); void handleAddSymbol(); }}>
            <input
              type="text"
              className="wl-add-input"
              aria-label={ui('添加自选代码', 'Symbol to add to watchlist')}
              placeholder="NASDAQ:AAPL"
              value={addValue}
              onChange={e => { setAddValue(e.target.value); setAddError(null); }}
              autoFocus
              autoComplete="off"
            />
            <Button type="submit" size="sm" aria-busy={addLoading || undefined} disabled={!addValue.trim()}>
              {ui('添加', 'Add')}
            </Button>
          </form>
        )}
        {addWaiting && <StateLine kind="loading">{ui('正在加载报价', 'Loading quote')}</StateLine>}
        {addError && <StateLine kind="error">{addError}</StateLine>}
        {aiConfirm && <StateLine kind="empty">{aiConfirm}</StateLine>}
        {saveFailed && <StateLine kind="error">{ui('保存失败，已撤回修改', 'Save failed; restored')}</StateLine>}

        <div ref={tilesRef} className="wl-groups">
          {quoteFailed &&<StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: retryQuotes }}>{ui('行情加载失败', 'Quotes failed to load')}</StateLine>}
          {sortedGroups.map(group => (
            <section key={group} className="wl-group" aria-labelledby={`wl-group-${groupOrder.indexOf(group)}`}>
              <h3 id={`wl-group-${groupOrder.indexOf(group)}`} className="wl-group-head">{sectorNames[group] || group}</h3>
              <div className="wl-tiles">
                {groups[group]!.map(st => {
                  const key = `${st.e}:${st.s}`;
                  const isFav = savedAs(key).length > 0;
                  const isActive = activeKey === key;
                  const line = quoteLine(st.s);
                  const label = ui(`选择 ${st.s}${line.spoken ? ui(`，${line.spoken}`, `, ${line.spoken}`) : ''}`, `Select ${st.s}${line.spoken ? `, ${line.spoken}` : ''}`);
                  const busy = busyKeys.has(pendingKey(storageKey, key));
                  return (
                    <div key={key} data-wl-key={`${group}:${key}`} className={`wl-tile${isActive ? ' active' : ''}`}>
                      <button type="button" className="wl-select" aria-label={label} title={label} aria-pressed={isActive} onClick={event => onSelect(st.s, tileExchange(st.s, st.e) ?? st.e, currentInterval, event.currentTarget)}>
                        <CompanyLogo symbol={st.s} />
                        <span className="wl-sym">{st.s}</span>
                        <span className={`wl-price${line.text.length > 10 ? ' wl-price-tight' : ''}${line.direction}`}>{line.text}</span>
                        {line.change && <span className={`wl-change${line.direction}`}>{line.change}</span>}
                      </button>
                      <button type="button" className={`wl-star${isFav ? ' on' : ''}`} aria-label={isFav ? ui(`取消收藏 ${st.s}`, `Remove ${st.s} from favorites`) : ui(`收藏 ${st.s}`, `Favorite ${st.s}`)} aria-pressed={isFav} aria-busy={busy || undefined} aria-disabled={busy || undefined} onClick={e => toggleFav(st.e, st.s, e)}><Star size={14} fill={isFav ? 'currentColor' : 'none'} aria-hidden="true" /></button>
                    </div>
                  );
                })}
              </div>
            </section>
          ))}
          {futures.length > 0 && <section className="wl-group wl-futures" aria-labelledby="wl-futures-title">
            <h3 id="wl-futures-title" className="wl-group-head">{ui('期货', 'Futures')}</h3>
            <div className="wl-tiles">
              {futures.map(([name, future]) => {
                const key = `${future.e}:${future.s}`;
                const isActive = activeKey === key;
                const contract = futuresContract(future.s);
                const line = quoteLine(future.q);
                const tick = contract ? ui(`，每跳 ${formatUsd(contract.tickValue)}`, `, ${formatUsd(contract.tickValue)}/tick`) : '';
                const spoken = line.spoken ? ui(ui(`，${line.spoken}`, `, ${line.spoken}`), `, ${line.spoken}`) : '';
                const label = ui(`选择 ${name}${tick}${spoken}`, `Select ${name}${tick}${spoken}`);
                return (
                  <div key={key} data-wl-key={`FUTURES:${key}`} className={`wl-tile${isActive ? ' active' : ''}`}>
                    <button type="button" className="wl-select" aria-label={label} title={label} aria-pressed={isActive} onClick={event => onSelect(future.s, future.e, currentInterval, event.currentTarget)}>
                      <span className="wl-avatar wl-avatar-fallback" aria-hidden="true">{name.slice(0, 2)}</span>
                      <span className="wl-sym">{name}</span>
                      <span className={`wl-price${line.text.length > 10 ? ' wl-price-tight' : ''}${line.direction}`}>{line.text}</span>
                      {line.change && <span className={`wl-change${line.direction}`}>{line.change}</span>}
                    </button>
                  </div>
                );
              })}
            </div>
          </section>}
          {!futures.length && !sortedGroups.length && <StateLine kind="empty">{ui('未找到标的，仅支持按代码或交易所搜索', 'No symbols found. Search matches ticker or exchange only')}</StateLine>}
          <div ref={leavesRef} aria-hidden="true" />
        </div>
    </div>
    </Drawer>
  );
}
