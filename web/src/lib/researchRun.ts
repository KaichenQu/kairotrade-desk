import { useSyncExternalStore } from 'react';
import { parseAnalysisChart, type AnalysisChartData } from './analysisChart';
import { NeedCreditsError } from './api';
import { canSaveResearch } from './questionSymbols';
import {
  ResearchError,
  loadResearchHistory,
  runResearch,
  storeResearchHistory,
  type ResearchSource,
  type SavedResearch,
} from './research';
import { ui } from '../i18n';

export interface ActiveResearch {
  chart?: AnalysisChartData;
  question: string;
  answer: string;
  sources: ResearchSource[];
  phases: { phase: string; message: string }[];
  warnings: string[];
  status: 'running' | 'complete' | 'stopped' | 'error';
  error?: string;
  errorId?: string;
  noRetry?: boolean;
  savedId?: string;
}

interface RunState { active: ActiveResearch | null; history: SavedResearch[]; storageFailed: boolean }

// The run outlives the view that started it: navigation never aborts. Only stop(), a new run or an owner change does.
// History is read lazily because the private-storage owner is not known when this module loads.
let state: RunState | null = null;
let controller: AbortController | null = null;
let generation = 0;
const listeners = new Set<() => void>();

function snapshot(): RunState {
  return state ??= { active: null, history: loadResearchHistory(), storageFailed: false };
}
function publish(next: Partial<RunState>) {
  state = { ...snapshot(), ...next };
  listeners.forEach(listener => listener());
}

if (typeof window !== 'undefined') window.addEventListener('kairo-private-owner-change', () => {
  generation++;
  controller?.abort();
  state = null;
  listeners.forEach(listener => listener());
});

export function useResearchRun(): RunState {
  return useSyncExternalStore(listener => { listeners.add(listener); return () => listeners.delete(listener); }, snapshot);
}

export const setActiveResearch = (active: ActiveResearch | null) => publish({ active });

// Each write starts from storage, not this tab's snapshot, so another tab's saves since then survive; once storage
// has failed, the in-memory list is the only copy of this page's records, so it stays the base.
export function setResearchHistory(update: (current: SavedResearch[]) => SavedResearch[]) {
  const { history: kept, storageFailed } = snapshot();
  const history = update(storageFailed ? kept : loadResearchHistory()).slice(0, 20);
  publish({ history, storageFailed: !storeResearchHistory(history) });
}

export function stopResearch() {
  controller?.abort();
  const { active } = snapshot();
  if (active) publish({ active: { ...active, status: 'stopped' } });
}

export async function startResearchRun(
  body: Parameters<typeof runResearch>[0],
  onNeedCredits: (error: NeedCreditsError) => void,
) {
  controller?.abort();
  const mine = new AbortController();
  controller = mine;
  const owner = generation;
  const current = () => !mine.signal.aborted && owner === generation;
  const result: ActiveResearch = {
    question: body.question,
    answer: '',
    sources: [],
    phases: [],
    warnings: [],
    status: 'running',
  };
  publish({ active: { ...result } });
  try {
    await runResearch(body, (event) => {
      if (!current()) return;
      if (event.chart) result.chart = parseAnalysisChart(event.chart) || result.chart;
      if (event.text) result.answer += event.text;
      if (event.source)
        result.sources = [...result.sources.filter((source) => source.id !== event.source!.id), event.source];
      if (event.phase)
        result.phases = [
          ...result.phases.filter((phase) => phase.phase !== event.phase),
          {
            phase: event.phase,
            message:
              event.message ||
              {
                context: ui('正在收集研究上下文', 'Collecting research context'),
                analysis: ui('正在分析可用信息', 'Analyzing available information'),
                complete: ui('研究已完成', 'Research complete'),
              }[event.phase],
          },
        ];
      if (event.warning) result.warnings = [...new Set([...result.warnings, event.warning])];
      publish({ active: { ...result } });
    }, mine.signal);
    if (!current()) return;
    if (!result.answer.trim()) throw new Error(ui('研究未返回分析内容，请重试。', 'The research returned no analysis. Please retry.'));
    result.status = 'complete';
    if (canSaveResearch(body.question)) {
      const saved: SavedResearch = {
        id: crypto.randomUUID(),
        question: body.question,
        symbol: body.symbol ?? '',
        answer: result.answer,
        sources: result.sources,
        chart: result.chart,
        createdAt: new Date().toISOString(),
      };
      result.savedId = saved.id;
      setResearchHistory((current) => [saved, ...current]);
    }
    publish({ active: { ...result } });
  } catch (error) {
    if (!current()) return;
    if (error instanceof NeedCreditsError) {
      onNeedCredits(error);
      result.noRetry = true;
    }
    result.status = 'error';
    result.error = error instanceof NeedCreditsError ? ui('研究额度不足，本次研究未运行。', 'Research quota is used up. This research did not run.')
      : error instanceof Error ? error.message : ui('研究暂时无法完成，请重试。', 'Research could not be completed. Please retry.');
    if (error instanceof ResearchError) result.errorId = error.requestId;
    publish({ active: { ...result } });
  }
}
