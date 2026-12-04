import { getLang, ui } from '../i18n';
import type { CreditsInfo } from './api';

export function yuanFromUnits(units: number | undefined, unitsPerYuan: number | undefined): number | null {
  if (!Number.isFinite(units) || !Number.isFinite(unitsPerYuan) || !unitsPerYuan || unitsPerYuan <= 0) return null;
  return units! / unitsPerYuan;
}

export function formatKits(units: number | undefined, unitsPerYuan: number | undefined, withUnit = true, maxDecimals = 6): string | null {
  const yuan = yuanFromUnits(units, unitsPerYuan);
  if (yuan === null) return null;
  // Floor so a balance never displays as more than it is (0.9996 must not read as 1);
  // units * 100 / unitsPerYuan is one rounding step, yuan * 100 is two and floors 0.9999 to 0.999899.
  const value = new Intl.NumberFormat('en-US', { maximumFractionDigits: maxDecimals, roundingMode: 'floor' }).format(units! * 100 / unitsPerYuan!);
  return withUnit ? `${value} Kits` : value;
}

// freeResetAt is RFC 3339 UTC (the next UTC midnight); absent or unparseable means no line.
export function freeResetText(freeResetAt: string | undefined): string | null {
  const at = freeResetAt ? new Date(freeResetAt) : null;
  if (!at || Number.isNaN(at.getTime())) return null;
  const when = new Intl.DateTimeFormat(getLang() === 'en' ? 'en-US' : 'zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(at);
  return ui(`Basic 额度 ${when} 重置`, `Basic allowance resets ${when}`);
}

// RFC 3339 → local calendar date (YYYY-MM-DD) for plan expiry; absent or unparseable means no text.
export function localDate(iso: string | null | undefined): string | null {
  const at = iso ? new Date(iso) : null;
  if (!at || Number.isNaN(at.getTime())) return null;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}`;
}

export function localDateTime(iso: string | null | undefined): string | null {
  const at = iso ? new Date(iso) : null;
  if (!at || Number.isNaN(at.getTime())) return null;
  return new Intl.DateTimeFormat(getLang() === 'en' ? 'en-US' : 'zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(at);
}

// Plan cards state allowances only as a multiple of Basic's daily number, to at most one decimal (15/10 is 1.5x, not 2x).
export function planMultiple(daily: number | undefined, basicDaily: number | undefined): string | null {
  if (!Number.isInteger(basicDaily) || basicDaily! <= 0 || !Number.isFinite(daily)) return null;
  return `${new Intl.NumberFormat('en-US', { maximumFractionDigits: 1 }).format(daily! / basicDaily!)}x Basic`;
}

export const planName =(plan: CreditsInfo['plan']) => plan === 'max' ? 'Max' : plan === 'pro' ? 'Pro' : 'Basic';

// Header badge: a paid plan shows only its name (the daily cap is a backstop, not advertised); Basic adds the day's
// remaining/limit when the server sent a consistent pair, and the welcome chats still unused.
export function creditsBadge(credits: CreditsInfo): { plan: string; paid: boolean; count: string | null; gift: number | null } {
  const paid = credits.plan === 'pro' || credits.plan === 'max';
  const remaining = credits.freeQuestionsRemaining, limit = credits.dailyFreeQuestionsLimit, gift = credits.welcomeQuestionsRemaining;
  const count = !paid && Number.isInteger(remaining) && Number.isInteger(limit) && limit! > 0 && remaining! >= 0 && remaining! <= limit! ? `${remaining}/${limit}` : null;
  return { plan: planName(credits.plan), paid, count, gift: !paid && Number.isInteger(gift) && gift! > 0 ? gift! : null };
}
