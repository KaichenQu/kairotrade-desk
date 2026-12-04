import { COMPANY_LOGOS } from '../../lib/companyLogos';
import { detectQuestionSymbols, proseSymbol, researchSymbol } from '../../lib/questionSymbols';

// Tickers the user wrote in the question win over the field. Editing the field afterwards pins it
// (pinned = the mentioned set at that moment) until the question names a different set.
export interface MentionContext {
  favorites: readonly string[];
  history: readonly { symbol?: string }[];
  symbol: string;
}

export function mentionedIn(text: string, { favorites, history, symbol }: MentionContext): string[] {
  const personal = [...favorites, ...history.map(item => researchSymbol(item.symbol)), proseSymbol(symbol)];
  return detectQuestionSymbols(text, COMPANY_LOGOS, personal);
}

// Order-independent, so reordering the same mentioned tickers keeps the manual field pinned.
export const pinSignature = (found: string[]) => [...found].sort().join(',');

export function unpinnedMentions(text: string, pinned: string, context: MentionContext): string[] {
  const found = mentionedIn(text, context);
  return pinSignature(found) === pinned ? [] : found;
}
