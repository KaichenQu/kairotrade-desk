// One axis for every row: entry −BELOW % … +ABOVE %, so one percent of price has the same length in every row.
export const BELOW = 10;
export const ABOVE = 20;

export interface LadderLevels { entry: number; stop: number; target1: number; noChase: number; price: number | null }

// Every value is a percent of the track width. Labels anchor outside the outermost mark on their side, so the
// stop label never sits on the dot or the no-chase tick (its right edge is at stopLabel), nor the target label
// (its left edge is at targetLabel). A stop or target beyond the axis sits on the track end and sets its *Clipped flag.
export interface LadderGeometry { entry: number; stop: number; target: number; noChase: number; price: number | null; stopLabel: number; targetLabel: number; stopClipped: boolean; targetClipped: boolean }

export function ladderGeometry({ entry, stop, target1, noChase, price }: LadderLevels): LadderGeometry {
  const raw = (value: number) => ((value / entry - 1) * 100 + BELOW) * 100 / (BELOW + ABOVE);
  const at = (value: number) => Math.min(100, Math.max(0, raw(value)));
  const marks = [at(noChase), ...(price == null ? [] : [at(price)])];
  const g = { entry: at(entry), stop: at(stop), target: at(target1), noChase: at(noChase), price: price == null ? null : at(price) };
  return { ...g, stopLabel: Math.min(g.stop, ...marks), targetLabel: Math.max(g.target, ...marks), stopClipped: raw(stop) < 0, targetClipped: raw(target1) > 100 };
}

// Shares that risk 1 % of the account on one R, never more than the account buys at entry; undefined when the
// account or R is missing or not positive.
export function shareCount(account: number | null | undefined, r: number, entry: number): number | undefined {
  if (!account || account <= 0 || !(r > 0)) return undefined;
  return Math.min(Math.floor(account * 0.01 / r + 1e-9), Math.floor(account / entry + 1e-9));
}

// The account field keeps whole dollars: everything from the first "." is cut, then only digits stay (spaces and
// thousands commas go), at most 12 of them.
export const accountDigits = (value: string) => value.split('.')[0].replace(/\D/g, '').slice(0, 12);

export const formatLevel = (value: number, decimals: number) => value.toFixed(decimals);
