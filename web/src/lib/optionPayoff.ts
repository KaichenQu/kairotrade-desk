export interface OptionLeg {
  type: 'call' | 'put';
  side: 'buy' | 'sell';
  strike: number;
  premium: number;
  quantity: number;
}

export interface OptionPayoffInput {
  expiry: string;
  legs: OptionLeg[];
  target: number;
  spot?: number;
  feePerContract: number;
  // Units per contract: 100 shares for equity options, the contract multiplier for futures options.
  multiplier?: number;
}

export interface OptionPayoffResult {
  targetProfit: number;
  netPremium: number;
  fees: number;
  netCost: number;
  maxProfit: number | null;
  maxLoss: number | null;
  profitUnlimited: boolean;
  lossUnlimited: boolean;
  breakevens: number[];
  breakevenRanges: { from: number; to: number | null }[];
  points: { price: number; profit: number }[];
  domain: { min: number; max: number };
  multiplier: number;
}

const DEFAULT_MULTIPLIER = 100;
const EPSILON = 1e-8;
const bounded = (value: number, min: number, max: number) => typeof value === 'number' && Number.isFinite(value) && value >= min && value <= max;

function invalid(field: string): never {
  throw Object.assign(new Error(`Invalid option input: ${field}`), { code: 'INVALID_OPTION_INPUT', field });
}

export function evaluateOptionPayoff(input: OptionPayoffInput): OptionPayoffResult {
  if (!input || typeof input !== 'object') invalid('input');
  if (typeof input.expiry !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(input.expiry)) invalid('expiry');
  const expiry = Date.parse(`${input.expiry}T00:00:00Z`);
  if (!Number.isFinite(expiry) || new Date(expiry).toISOString().slice(0, 10) !== input.expiry) invalid('expiry');
  if (!Array.isArray(input.legs) || input.legs.length < 1 || input.legs.length > 4) invalid('legs');
  if (!bounded(input.target, 0, 1e7)) invalid('target');
  if (input.spot !== undefined && !bounded(input.spot, Number.MIN_VALUE, 1e7)) invalid('spot');
  if (!bounded(input.feePerContract, 0, 10000)) invalid('feePerContract');
  const MULTIPLIER = input.multiplier ?? DEFAULT_MULTIPLIER;
  if (!bounded(MULTIPLIER, Number.MIN_VALUE, 1e6)) invalid('multiplier');
  for (const leg of input.legs) {
    if (!leg || !['call', 'put'].includes(leg.type) || !['buy', 'sell'].includes(leg.side)) invalid('leg');
    if (!bounded(leg.strike, Number.MIN_VALUE, 1e7)) invalid('strike');
    if (!bounded(leg.premium, 0, 1e7)) invalid('premium');
    if (!Number.isInteger(leg.quantity) || !bounded(leg.quantity, 1, 10000)) invalid('quantity');
  }

  const signedQuantity = (leg: OptionLeg) => (leg.side === 'buy' ? 1 : -1) * leg.quantity;
  const netPremium = input.legs.reduce((sum, leg) => sum + signedQuantity(leg) * leg.premium * MULTIPLIER, 0);
  const fees = input.legs.reduce((sum, leg) => sum + leg.quantity * input.feePerContract, 0);
  const profitAt = (price: number) => input.legs.reduce((sum, leg) => {
    const intrinsic = leg.type === 'call' ? Math.max(0, price - leg.strike) : Math.max(0, leg.strike - price);
    return sum + signedQuantity(leg) * MULTIPLIER * (intrinsic - leg.premium);
  }, -fees);

  // Expiration P&L is linear between strikes. The final call slope determines
  // unbounded risk; the plotted range is never used to estimate that risk.
  const knots = [...new Set([0, ...input.legs.map(leg => leg.strike)])].sort((a, b) => a - b);
  const values = knots.map(profitAt);
  const tailSlope = input.legs.reduce((sum, leg) => sum + (leg.type === 'call' ? signedQuantity(leg) * MULTIPLIER : 0), 0);
  const breakevens: number[] = [];
  const breakevenRanges: OptionPayoffResult['breakevenRanges'] = [];
  const zero = (value: number) => Math.abs(value) < EPSILON;
  function zeroRange(from: number, to: number | null) {
    const previous = breakevenRanges[breakevenRanges.length - 1];
    if (previous && previous.to === from) previous.to = to;
    else breakevenRanges.push({ from, to });
  }
  for (let index = 0; index < knots.length - 1; index += 1) {
    const left = knots[index], right = knots[index + 1];
    const a = values[index], b = values[index + 1];
    if (zero(a) && zero(b)) zeroRange(left, right);
    else {
      if (zero(a)) breakevens.push(left);
      if (zero(b)) breakevens.push(right);
      if ((a < 0 && b > 0) || (a > 0 && b < 0)) breakevens.push(left - a * (right - left) / (b - a));
    }
  }
  const last = knots[knots.length - 1];
  const lastValue = values[values.length - 1];
  if (tailSlope === 0 && zero(lastValue)) zeroRange(last, null);
  else if (tailSlope !== 0) {
    const root = last - lastValue / tailSlope;
    if (root >= last) breakevens.push(root);
  }
  const isolatedRoots = [...new Set(breakevens.map(value => Math.max(0, value)))].sort((a, b) => a - b)
    .filter((value, index, all) => (index === 0 || Math.abs(value - all[index - 1]) > EPSILON) && !breakevenRanges.some(range => value >= range.from && (range.to === null || value <= range.to)));
  const max = Math.max(last * 1.35, input.target * 1.2, (input.spot || 0) * 1.35, 1);
  const prices = [...new Set([...Array.from({ length: 65 }, (_, index) => max * index / 64), ...knots, ...isolatedRoots, input.target, ...(input.spot ? [input.spot] : [])])].filter(value => value <= max).sort((a, b) => a - b);
  return {
    targetProfit: profitAt(input.target), netPremium, fees, netCost: netPremium + fees,
    maxProfit: tailSlope > 0 ? null : Math.max(...values),
    maxLoss: tailSlope < 0 ? null : Math.max(0, -Math.min(...values)),
    profitUnlimited: tailSlope > 0, lossUnlimited: tailSlope < 0,
    breakevens: isolatedRoots, breakevenRanges,
    points: prices.map(price => ({ price, profit: profitAt(price) })),
    domain: { min: 0, max }, multiplier: MULTIPLIER,
  };
}
