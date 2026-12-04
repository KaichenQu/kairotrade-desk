// Crockford base32 as the backend's normalizeCode reads it: O is 0 and I, L are 1; only U and characters outside the alphabet are invalid.
const BODY = /^[0-9A-HJKMNP-TV-Z]{12}$/;

// Canonical `KT-XXXX-XXXX-XXXX`, or null when the input is not 12 valid characters (optional KT prefix, any case, dashes and spaces ignored).
export function normalizeRedeemCode(input: string): string | null {
  let raw = input.toUpperCase().replace(/[\s-]/g, '');
  if (raw.startsWith('KT') && raw.length === 14) raw = raw.slice(2);
  raw = raw.replace(/O/g, '0').replace(/[IL]/g, '1');
  return BODY.test(raw) ? `KT-${raw.slice(0, 4)}-${raw.slice(4, 8)}-${raw.slice(8)}` : null;
}

// The canonical code once the input is unambiguously complete, for auto-submit. Unlike normalizeRedeemCode a leading KT
// always counts as the prefix, so typing `KT-` first never submits at the tenth body character; such codes still submit by button.
export function completeRedeemCode(input: string): string | null {
  const raw = input.toUpperCase().replace(/[\s-]/g, '');
  const body = raw.startsWith('KT') ? raw.slice(2) : raw;
  return body.length === 12 ? normalizeRedeemCode(body) : null;
}

// As-you-type display: upper-case, anything outside the code alphabet, dashes and spaces dropped; grouping is left to the user.
export const formatRedeemInput = (input: string) => input.toUpperCase().replace(/[^0-9A-Z\s-]/g, '').slice(0, 24);
