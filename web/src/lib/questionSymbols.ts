// Pure helpers for question text: ticker normalisation and detection, and the privacy rule for saving a result.
export const SYMBOL_PATTERN = /^(?:[A-Z][A-Z0-9_]{0,15}:)?[A-Z0-9^][A-Z0-9.!^=-]{0,23}$/;

export function researchSymbol(value: unknown): string {
  if (typeof value !== 'string') return '';
  const symbol = value.trim().toUpperCase();
  if (!/^(?:[A-Z][A-Z0-9_]{0,15}:)?[A-Z0-9^][A-Z0-9.^=-]{0,23}$/.test(symbol)) return '';
  return symbol.replace(/^(?:NASDAQ|NYSE|AMEX|CBOE|US):/, '');
}

export const proseSymbol = (value: string) => {
  const s = value.trim().toUpperCase();
  return researchSymbol(s) || (SYMBOL_PATTERN.test(s) ? s : '');
};

// Qualified (NASDAQ:TSLA) and cashtag ($TSLA) forms always count. A bare word counts only when it is
// typed in capitals, has 3+ characters and is in `known`; two-letter words such as MA or ON stay prose.
// shortcut: no company-name map exists in the codebase, so names like 英伟达 are not detected.
const TOKEN = /\$?[A-Za-z][A-Za-z0-9_]{0,15}:[A-Za-z0-9^][A-Za-z0-9.^=!-]{0,23}|\$?[A-Za-z0-9^][A-Za-z0-9.^=!-]{0,23}/g;

// A `/` between tickers (TSLA/AAPL, $TSLA/$AAPL, BRK.B/AAPL) is a delimiter. A whitespace-delimited word is a URL or path
// (all its tokens rejected) when it has `://`, or any `/` segment is empty after trimming (a root path such as 打开/TSLA or (/TSLA)) or not ticker-shaped: a cashtag or an uppercase
// (optionally exchange-qualified) symbol. Characters outside the ticker alphabet around a segment (CJK prose, trailing punctuation) are ignored.
function inUrlOrPath(text: string, index: number, length: number): boolean {
  let start = index, end = index + length;
  while (start > 0 && !/\s/.test(text[start - 1])) start--;
  while (end < text.length && !/\s/.test(text[end])) end++;
  const word = text.slice(start, end);
  if (!word.includes('/')) return word.includes('://');
  if (word.includes('://')) return true;
  return word.split('/').some((part) => {
    const segment = part.replace(/^[^A-Za-z0-9$^]+|[^A-Za-z0-9!^=]+$/g, '');
    return segment === '' || (!/^\$[A-Za-z]/.test(segment) && !SYMBOL_PATTERN.test(segment));
  });
}

// Questions about the user's own holdings or accounts are never saved to recent research.
// 持仓(?!量) keeps 持仓量 (open interest) out of that rule.
export function canSaveResearch(question: string): boolean {
  return !/持仓(?!量)|组合|账户|资产|余额|我的|portfolio|account|balance|my\s/i.test(question);
}

// Built-in tickers that are also everyday English words (from /usr/share/dict/words against COMPANY_LOGOS and the
// server's stored universe, internal/market/universe.go); written bare in a sentence they are prose, so they need a
// cashtag, an exchange prefix or the user's own set.
export const AMBIGUOUS_WORDS = new Set(['APP', 'ARM', 'BULL', 'CAT', 'COIN', 'COST', 'DASH', 'FIG', 'GRAB', 'HOOD', 'HUT', 'LITE', 'LOW', 'NET', 'NOW', 'ONTO', 'OPEN', 'OWL', 'PATH', 'PINS', 'PLUG', 'POET', 'PURR', 'RIG', 'RIOT', 'SHOP', 'SNAP', 'SNOW', 'WELL']);

// `known` is the built-in ticker set; `personal` is the user's own (watchlist, history, field) and lifts the ambiguity rule.
export function detectQuestionSymbols(text: string, known: Iterable<string>, personal: Iterable<string> = []): string[] {
  const knownSet = new Set(known);
  const personalSet = new Set(personal);
  const found: string[] = [];
  for (const match of text.matchAll(TOKEN)) {
    const before = text[match.index! - 1];
    if (before && /[A-Za-z0-9_]/.test(before)) continue;
    if (inUrlOrPath(text, match.index!, match[0].length)) continue;
    const cashtag = match[0][0] === '$';
    if (cashtag && !/^[A-Za-z]/.test(match[0].slice(1))) continue; // $100 and $1.50 are amounts, not tickers
    const token = match[0].slice(cashtag ? 1 : 0).replace(/[.=-]+$/, '');
    let symbol = '';
    if (token.includes(':')) {
      if (cashtag || /^[A-Z][A-Z0-9_]*:/.test(token)) symbol = proseSymbol(token);
    } else if (cashtag) symbol = proseSymbol(token);
    else {
      const bare = token.replace(/!+$/, '');
      const candidate = proseSymbol(bare);
      if (bare.length >= 3 && bare === bare.toUpperCase() && (personalSet.has(candidate) || (knownSet.has(candidate) && !AMBIGUOUS_WORDS.has(candidate)))) symbol = candidate;
    }
    if (symbol && !found.includes(symbol)) found.push(symbol);
  }
  return found;
}
