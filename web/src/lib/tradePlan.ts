// Parses pasted candidate trades ("TXN 买入 277.06 / 止损 258.17 / 止盈 334.03，R 3.02"), one per line, and derives their risk metrics.
export type Direction = 'long' | 'short';
export type RowFlag = 'rMismatch' | 'duplicate';
export type IssueReason = 'format' | 'price' | 'geometry' | 'direction';
export type PlanRow = {
  symbol: string;
  direction: Direction;
  entry: number;
  stop: number;
  target: number;
  risk: number;
  reward: number;
  riskPct: number;
  rewardPct: number;
  computedR: number;
  suppliedR?: number;
  flags: RowFlag[];
  lineNumber: number;
  raw: string;
  previousLine?: number;
};
export type PlanIssue = {
  lineNumber: number;
  raw: string;
  flag: RowFlag | 'invalid';
  reason?: IssueReason;
  symbol?: string;
  previousLine?: number;
  suppliedR?: number;
  computedR?: number;
};
export type PlanState = 'waiting' | 'triggered' | 'invalidated' | 'reached' | 'unknown';

type Slot = 'entry' | 'stop' | 'target' | 'r';
type Parsed = Omit<PlanRow, 'flags' | 'lineNumber' | 'raw'>;

const SLOT_OF: Record<string, Slot> = {
  买入: 'entry', 卖出: 'entry', 做多: 'entry', 做空: 'entry', 入场: 'entry',
  buy: 'entry', sell: 'entry', long: 'entry', short: 'entry', entry: 'entry',
  止损: 'stop', sl: 'stop', stop: 'stop', stoploss: 'stop',
  止盈: 'target', 目标: 'target', tp: 'target', target: 'target', takeprofit: 'target',
  r: 'r',
};
const DIRECTION_OF: Record<string, Direction> = { 买入: 'long', 做多: 'long', buy: 'long', long: 'long', 卖出: 'short', 做空: 'short', sell: 'short', short: 'short' };

// Groups: 1 CJK label, 2 English label (not glued to more letters/digits, so TP1 or SLB stay words), 3 word, 4 number.
const TOKEN = /(买入|卖出|做多|做空|入场|止损|止盈|目标)|(stop\s+loss|take\s+profit|buy|sell|long|short|entry|stop|sl|tp|target|r)(?![a-z0-9.!-]*[a-z0-9])|([a-z][a-z0-9.!-]*)|([+−-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?)/gi;
const SYMBOL = /^[A-Za-z][A-Za-z0-9.!-]{0,9}$/;
const R_TOLERANCE = 0.05 + 1e-9;

function normalise(line: string): string {
  return line
    .normalize('NFKC') // full-width digits, letters and ，：；／（） become ASCII; NBSP becomes a space
    .replace(/[、。]/g, ' ')
    // Thousands separators: 1,210.12 → 1210.12, but 334.03,R and 100,105,85 stay separate numbers.
    .replace(/(?<![\d.])\d{1,3}(?:,\d{3})+(?!\d|,\d)/g, n => n.replace(/,/g, ''));
}

function parseLine(raw: string): Parsed | { symbol?: string; reason: IssueReason } {
  let symbol: string | undefined;
  let pending: Slot | null = null;
  let labelled = false;
  let said: Direction | undefined;
  const slots: Partial<Record<Slot, number>> = {};
  const loose: number[] = [];
  for (const [, cjk, label, word, num] of normalise(raw).matchAll(TOKEN)) {
    if (cjk || label) {
      const name = (cjk || label).toLowerCase().replace(/\s+/g, '');
      if (!symbol && label && !labelled && SYMBOL.test(label) && !(name in DIRECTION_OF) && name !== 'entry') {
        symbol = label.toUpperCase();
        continue;
      }
      pending = SLOT_OF[name];
      said ??= DIRECTION_OF[name];
      labelled = true;
    } else if (word) {
      const clean = word.replace(/[.!-]+$/, '');
      if (!symbol && SYMBOL.test(clean) && !(clean.toLowerCase() in SLOT_OF)) symbol = clean.toUpperCase();
    } else if (num && symbol) { // Numbers before the symbol (list numbering such as "1.") are ignored.
      const value = /^\d+(?:\.\d+)?$/.test(num) ? Number(num) : NaN;
      if (pending && slots[pending] === undefined) slots[pending] = value;
      else loose.push(value);
      pending = null;
    }
  }
  if (!symbol) return { reason: 'format' };
  // Positional fill: entry, stop, target, then R only when the line carries no labels at all (else a trailing number is just text).
  for (const slot of (labelled ? ['entry', 'stop', 'target'] : ['entry', 'stop', 'target', 'r']) as Slot[]) {
    if (slots[slot] === undefined && loose.length) slots[slot] = loose.shift();
  }
  const { entry, stop, target, r: suppliedR } = slots;
  if (entry === undefined || stop === undefined || target === undefined) return { symbol, reason: 'format' };
  if (![entry, stop, target, ...(suppliedR === undefined ? [] : [suppliedR])].every(Number.isFinite) || !(entry > 0 && stop > 0 && target > 0)) return { symbol, reason: 'price' };
  const direction: Direction | null = stop < entry && entry < target ? 'long' : target < entry && entry < stop ? 'short' : null;
  if (!direction) return { symbol, reason: 'geometry' };
  if (said && said !== direction) return { symbol, reason: 'direction' };
  const risk = Math.abs(entry - stop);
  const reward = Math.abs(target - entry);
  const riskPct = (risk / entry) * 100;
  const rewardPct = (reward / entry) * 100;
  const computedR = reward / risk;
  if (![riskPct, rewardPct, computedR].every(Number.isFinite)) return { symbol, reason: 'price' };
  return {
    symbol, direction, entry, stop, target, risk, reward,
    riskPct, rewardPct, computedR,
    ...(suppliedR !== undefined ? { suppliedR } : {}),
  };
}

export function parseTradePlan(text: string): { rows: PlanRow[]; issues: PlanIssue[] } {
  const rows: PlanRow[] = [];
  const invalid: PlanIssue[] = [];
  text.split(/\r\n?|\n/).forEach((raw, index) => {
    const trimmed = raw.trim();
    if (!trimmed) return;
    const lineNumber = index + 1;
    const parsed = parseLine(trimmed);
    // The last line for a symbol wins, even a bad one: an outdated plan must not stay on screen.
    const earlier = parsed.symbol ? rows.findIndex(row => row.symbol === parsed.symbol) : -1;
    const previous = earlier >= 0 ? rows.splice(earlier, 1)[0] : undefined;
    if ('reason' in parsed) {
      invalid.push({ lineNumber, raw: trimmed, flag: 'invalid', reason: parsed.reason, ...(parsed.symbol ? { symbol: parsed.symbol } : {}) });
      return;
    }
    const flags: RowFlag[] = [];
    if (previous) flags.push('duplicate');
    if (parsed.suppliedR !== undefined && Math.abs(parsed.computedR - parsed.suppliedR) > R_TOLERANCE) flags.push('rMismatch');
    rows.push({ ...parsed, flags, lineNumber, raw: trimmed, ...(previous ? { previousLine: previous.lineNumber } : {}) });
  });
  const warnings = rows.flatMap(row => row.flags.map((flag): PlanIssue => ({
    lineNumber: row.lineNumber, raw: row.raw, flag, symbol: row.symbol,
    ...(flag === 'duplicate' ? { previousLine: row.previousLine } : { suppliedR: row.suppliedR, computedR: row.computedR }),
  })));
  return { rows, issues: [...invalid, ...warnings].sort((a, b) => a.lineNumber - b.lineNumber) };
}

function median(values: number[]): number | null {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = sorted.length >> 1;
  return sorted.length % 2 ? sorted[mid] : sorted[mid - 1] + (sorted[mid] - sorted[mid - 1]) / 2;
}

export function planSummary(rows: PlanRow[]): { count: number; medianR: number | null; atLeast2R: number; medianRiskPct: number | null } {
  return {
    count: rows.length,
    medianR: median(rows.map(row => row.computedR)),
    atLeast2R: rows.filter(row => row.computedR >= 2).length,
    medianRiskPct: median(rows.map(row => row.riskPct)),
  };
}

export function positionSize(row: PlanRow, riskDollars: number): { shares: number; notional: number } | undefined {
  if (!Number.isFinite(riskDollars) || riskDollars <= 0) return { shares: 0, notional: 0 };
  // The epsilon absorbs float noise in risk (e.g. 0.1 stored as 0.10000000001) so an exact multiple is not floored one share short.
  const shares = Math.floor(riskDollars / row.risk + 1e-9);
  const notional = shares * row.entry;
  return Number.isFinite(shares) && Number.isFinite(notional) ? { shares, notional } : undefined;
}

// Signed percent move from entry in the trade's favour: negative toward the stop, positive toward the target.
export function quoteOffset(row: PlanRow, price: number): number {
  // Same operation order as riskPct/rewardPct, so a price exactly at the stop or target compares equal.
  return (row.direction === 'long' ? 1 : -1) * ((price - row.entry) / row.entry) * 100;
}

// Where the current price sits inside the plan; it says nothing about fills or earlier crossings.
export function planState(row: PlanRow, price: number | undefined): PlanState {
  if (price === undefined || !Number.isFinite(price) || price <= 0) return 'unknown';
  const q = quoteOffset(row, price);
  return q <= -row.riskPct ? 'invalidated' : q >= row.rewardPct ? 'reached' : q >= 0 ? 'triggered' : 'waiting';
}
