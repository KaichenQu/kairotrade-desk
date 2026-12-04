import { privateStorageKey } from './privateStorage';

// Registry of every browser-storage key the app owns. The version lives here, never in the stored bytes:
// wrapping values in an envelope would orphan every value already saved. A future format change bumps
// `version`, registers a new `base` (`…-v2`) and lists the old physical key under `legacy`.
export type Area = 'local' | 'session';
export interface StoreKey {
  base: string;
  area: Area;
  // Owner-scoped keys get `:<owner>` appended (privateStorage.ts): `user-<id>`, `preview` or `signed-out`.
  owner: boolean;
  version: number;
  // Physical keys from older releases; dropLegacy removes them.
  legacy?: { key: string; area: Area }[];
}

const key = (base: string, area: Area, owner: boolean, legacy?: StoreKey['legacy'], version = 1): StoreKey =>
  ({ base, area, owner, version, ...(legacy ? { legacy } : {}) });

export const KEYS = {
  lang: key('ab-lang', 'local', false),
  // v2 holds only a choice made in the appearance picker. The old `ab-theme` was written on every mount, so it cannot tell a choice from a default.
  theme: key('ab-theme-v2', 'local', false, [{ key: 'ab-theme', area: 'local' }], 2),
  marketColors: key('ab-market-colors', 'local', false),
  chartSymbol: key('ab-symbol', 'local', false),
  chartExchange: key('ab-exchange', 'local', false),
  // v2 drops periods saved before the per-class defaults, so the first load uses defaultPeriod.
  chartInterval: key('ab-interval-v2', 'local', false, [{ key: 'ab-interval', area: 'local' }], 2),
  chartSnapshots: key('kairo-chart-snapshots:v1', 'local', false),
  chartIndicators: key('kairo-chart-indicators-v1', 'local', false),
  // Pane heights in px by indicator config id.
  chartPaneHeights: key('kairo-chart-pane-heights-v1', 'local', false),
  sessionLevels: key('ab-session-levels', 'local', false),
  newsCache: key('ab-news-zh-v1', 'local', false),
  newsCacheEn: key('ab-news-en-v1', 'local', false),
  // Suffix `<exchange>:<symbol>` goes between the base and the owner.
  aiSignals: key('kairo-ai-signals', 'local', true),
  // Chart drawings; suffix `<exchange>:<symbol>` like aiSignals, no interval, so a drawing shows on every period.
  chartDrawings: key('kairo-chart-drawings-v1', 'local', true),
  watchlistFavs: key('ab-watchlist-favs', 'local', true, [{ key: 'ab-watchlist-favs', area: 'local' }]),
  researchTasks: key('kairo-research-tasks-v1', 'local', true), // Retired key kept only for clearing.
  researchHistory: key('kairo-research-history-v1', 'local', true),
  customAgent: key('kairo-custom-research-agent-v1', 'local', true), // Retired key kept only for clearing.
  researchProvider: key('kairo-research-provider-v1', 'local', true),
  tradePlanText: key('kairo-trade-plan-text-v1', 'local', true),
  tradePlanRisk: key('kairo-trade-plan-risk-v1', 'local', true),
  // Account size typed on the scan page; scoped per owner like tradePlanRisk.
  scanAccount: key('kairo-scan-account-v1', 'local', true),
  llmCustom: key('ab-llm-custom', 'session', true, [{ key: 'ab-llm-custom', area: 'local' }]),
  shotDraft: key('kairo-shot-draft', 'session', true),
  plaidAttempt: key('kairo-plaid-link-attempt', 'session', false),
  // Written into the SnapTrade popup's own sessionStorage and read by main.tsx before React mounts.
  snaptradePopup: key('kairo-snaptrade-popup', 'session', false),
  authReturn: key('kairo-auth-return', 'session', false),
  // The desk's 做空 toggle: `1` shows short plans next to the long ones; off when absent.
  deskShort: key('kairo-desk-short-v1', 'local', true),
  // Desktop sidebar: `expanded` or `collapsed` (the default).
  sidebar: key('kairo:sidebar', 'local', false),
} satisfies Record<string, StoreKey>;

// auth-js keeps its session when even a local sign-out cannot reach the server, so a forced sign-out drops it here.
export function removeAuthSession(storageKey: string): void {
  for (const key of [storageKey, `${storageKey}-code-verifier`]) {
    try { localStorage.removeItem(key); } catch { /* Blocked storage holds no session to remove. */ }
  }
}

// "清除本机研究数据" in Settings clears exactly these for the current owner.
export const OWNER_RESEARCH_DATA = [KEYS.researchHistory, KEYS.researchTasks, KEYS.customAgent, KEYS.watchlistFavs, KEYS.tradePlanText, KEYS.tradePlanRisk];

export function physicalKey(k: StoreKey, suffix?: string): string {
  const base = suffix ? `${k.base}:${suffix}` : k.base;
  return k.owner ? privateStorageKey(base) : base;
}

// The Storage object itself, for the few callers that must keep a throwing write (a failure there is reported by the caller).
export const storageArea = (area: Area): Storage => (area === 'local' ? localStorage : sessionStorage);

// The helpers below never throw: blocked storage, quota and privacy modes read as empty and write as false.
// `at` overrides the physical key for callers that captured it earlier (owner may have changed since).
export function readRaw(k: StoreKey, at = physicalKey(k)): string | null {
  try { return storageArea(k.area).getItem(at); } catch { return null; }
}

export function writeRaw(k: StoreKey, value: string, at = physicalKey(k)): boolean {
  try { storageArea(k.area).setItem(at, value); return true; } catch { return false; }
}

export function removeRaw(k: StoreKey, at = physicalKey(k)): void {
  try { storageArea(k.area).removeItem(at); } catch { /* Nothing to clear when storage is blocked. */ }
}

// Parsed JSON, or `fallback` when the key is missing, unreadable or not JSON.
export function readJSON(k: StoreKey, fallback: unknown, at = physicalKey(k)): unknown {
  try {
    const raw = storageArea(k.area).getItem(at);
    return raw ? JSON.parse(raw) : fallback;
  } catch { return fallback; }
}

export function writeJSON(k: StoreKey, value: unknown, at = physicalKey(k)): boolean {
  try { storageArea(k.area).setItem(at, JSON.stringify(value)); return true; } catch { return false; }
}

// The suffixes (`<exchange>:<symbol>`) saved under an owner-scoped key for the current owner.
export function ownerSuffixes(k: StoreKey): string[] {
  const owner = privateStorageKey('');
  const found: string[] = [];
  try {
    const area = storageArea(k.area);
    for (let index = 0; index < area.length; index++) {
      const key = area.key(index);
      if (key && key.startsWith(`${k.base}:`) && key.endsWith(owner) && key.length > k.base.length + owner.length + 1)
        found.push(key.slice(k.base.length + 1, -owner.length));
    }
  } catch { /* Blocked storage holds nothing. */ }
  return found;
}

// Throws like a raw Storage call; callers decide whether the cleanup sits inside their own try.
export function dropLegacy(k: StoreKey): void {
  for (const old of k.legacy || []) storageArea(old.area).removeItem(old.key);
}
