import { useEffect, useRef, useState } from 'react';
import type { ChartContext } from '../../../lib/chartContext';
import { type ResearchView, type SavedResearch } from '../../../lib/research';
import { SYMBOL_PATTERN, proseSymbol } from '../../../lib/questionSymbols';
import { coarsePointer } from '../pointer';
import { mentionedIn, pinSignature, unpinnedMentions } from '../researchMentions';

interface Options {
  view: ResearchView;
  searchParams: URLSearchParams;
  history: SavedResearch[];
  favorites: readonly string[];
}

// The research form's own state: question and symbol, mention detection and pending focus.
export function useResearchComposer({ view, searchParams, history, favorites }: Options) {
  const [symbol, setSymbol] = useState('');
  const [question, setQuestion] = useState('');
  const [chartContext, setChartContext] = useState<ChartContext | null>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const symbolRef = useRef<HTMLInputElement>(null);
  const [symbolError, setSymbolError] = useState('');
  const pendingFocus = useRef<{ target: 'symbol' | 'question'; from: Element | null } | null>(null);

  // The chart context describes one symbol: submitting another symbol drops it (exchange prefixes ignored).
  function contextFor(submitted: string): ChartContext | null {
    if (!chartContext) return null;
    const bare = (value: string) => value.split(':').pop()!.trim().toUpperCase();
    if (submitted && bare(submitted) === bare(chartContext.symbol)) return chartContext;
    setChartContext(null);
    return null;
  }

  function focusPending() {
    const pending = pendingFocus.current;
    if (!pending || view !== 'research') return;
    pendingFocus.current = null;
    // The user moved focus before this frame ran (e.g. clicked the symbol field): typing must stay there.
    const active = document.activeElement;
    if (active && active !== document.body && active !== pending.from) return;
    if (!coarsePointer()) (pending.target === 'symbol' ? symbolRef : inputRef).current?.focus();
  }
  // Runs after the research composer renders.
  useEffect(focusPending, [view]);
  function queueFocus(target: 'symbol' | 'question') {
    pendingFocus.current = { target, from: document.activeElement };
    if (view === 'research') requestAnimationFrame(focusPending);
  }

  // Tickers the user wrote in the question win over the field (see researchMentions.ts).
  const [mentionNote, setMentionNote] = useState('');
  const [mentionChoices, setMentionChoices] = useState<string[]>([]);
  const pinnedMentions = useRef('');
  const mentionTimer = useRef<ReturnType<typeof setTimeout>>();
  useEffect(() => () => clearTimeout(mentionTimer.current), []);
  const mentionContext = () => ({ favorites, history, symbol });
  const mentions = (text: string) => mentionedIn(text, mentionContext());
  const unpinned = (text: string) => unpinnedMentions(text, pinnedMentions.current, mentionContext());
  function clearMentions() {
    clearTimeout(mentionTimer.current);
    pinnedMentions.current = '';
    setMentionNote('');
    setMentionChoices([]);
  }
  function editQuestion(value: string) {
    setQuestion(value);
    setMentionNote('');
    setMentionChoices([]);
    clearTimeout(mentionTimer.current);
    mentionTimer.current = setTimeout(() => {
      const found = unpinned(value);
      if (found.length > 1) setMentionChoices(found);
      else if (found.length === 1 && found[0] !== proseSymbol(symbol)) { setSymbol(found[0]); setSymbolError(''); setMentionNote(found[0]); }
    }, 350);
  }
  function changeSymbol(value: string) {
    const next = value.toUpperCase();
    clearTimeout(mentionTimer.current);
    pinnedMentions.current = pinSignature(mentions(question));
    setMentionNote('');
    setMentionChoices([]);
    setSymbol(next);
    setSymbolError('');
  }
  // At send time: the symbol to research, or null when the question names several tickers and the user must choose.
  function symbolFromQuestion(text: string, chosen: string): string | null {
    clearTimeout(mentionTimer.current);
    const found = unpinned(text);
    if (found.length > 1) { setMentionNote(''); setMentionChoices(found); return null; }
    if (found.length === 1 && found[0] !== proseSymbol(chosen)) { setMentionNote(found[0]); return found[0]; }
    return chosen;
  }

  // Drafts kept across the sign-in redirect come back through the URL.
  useEffect(() => {
    if (view !== 'research') return;
    const prompt = searchParams.get('question');
    const ticker = searchParams.get('symbol')?.trim().toUpperCase();
    if (prompt && prompt.length <= 2000) setQuestion(prompt);
    if (ticker && SYMBOL_PATTERN.test(ticker)) setSymbol(ticker);
    if (prompt && !coarsePointer()) requestAnimationFrame(() => inputRef.current?.focus());
  }, [searchParams, view]);

  // Shows a saved result's question and symbol in the form.
  function load(saved: SavedResearch) {
    setQuestion(saved.question);
    setSymbol(saved.symbol || '');
    setSymbolError('');
  }
  // Empties the form (chart context stays).
  function clear() {
    setQuestion('');
    setSymbol('');
    setSymbolError('');
    clearMentions();
  }
  function reset() {
    clear();
  }

  return {
    question, setQuestion, symbol, setSymbol, symbolError, setSymbolError,
    chartContext, setChartContext, inputRef, symbolRef,
    mentionNote, mentionChoices, contextFor, queueFocus, editQuestion, changeSymbol, symbolFromQuestion, load, clear, reset,
  };
}

export type ResearchComposerState = ReturnType<typeof useResearchComposer>;
