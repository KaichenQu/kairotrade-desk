import { useLayoutEffect } from 'react';
import { ArrowUp, Square, X } from 'lucide-react';
import { Select, SelectOption } from '../../../components/ui/Select';
import type { ResearchCapabilities } from '../../../lib/research';
import { stopResearch } from '../../../lib/researchRun';
import { isHighProvider, providerLabel, selectableProviders, setResearchProvider, type ResearchProvider } from '../../../lib/localModel';
import { useCredits } from '../../../contexts/CreditsContext';
import { ui } from '../../../i18n';
import type { ResearchComposerState } from '../hooks/useResearchComposer';
import type { researchConfigState } from '../configState';
import { coarsePointer } from '../pointer';

interface Props {
  home?: boolean;
  /** The one-line form on 市场: no key hint, and the configuration line only when sending is blocked. */
  compact?: boolean;
  form: ResearchComposerState;
  hasResult: boolean;
  running: boolean;
  canResearch: boolean;
  researchProvider: ResearchProvider;
  capabilities: ResearchCapabilities | null;
  capabilityError: string;
  config: ReturnType<typeof researchConfigState>;
  onStart: () => void;
}

export default function ResearchComposer({
  home, compact, form, hasResult, running, canResearch, researchProvider,
  capabilities, capabilityError, config, onStart,
}: Props) {
  const { credits } = useCredits();
  const {
    question, symbol, symbolError, chartContext, setChartContext,
    inputRef, symbolRef, mentionNote, mentionChoices, editQuestion, changeSymbol,
  } = form;
  const { byokMissing, configurationLabel, sendBlocked } = config;
  const busy = running;
  useLayoutEffect(() => {
    const input = inputRef.current;
    if (!input) return;
    const grow = () => {
      input.style.height = 'auto';
      input.style.height = `${input.scrollHeight}px`;
    };
    grow();
    let width = input.clientWidth;
    const observer = new ResizeObserver(() => {
      if (input.clientWidth === width) return;
      width = input.clientWidth;
      grow();
    });
    observer.observe(input);
    return () => observer.disconnect();
  }, [question, inputRef]);

  return (
    <form
      className={`rw-composer${running ? ' rw-composer-running' : ''}`}
      aria-busy={busy || undefined}
      onSubmit={(event) => {
        event.preventDefault();
        onStart();
      }}
    >
      <label className="ui-visually-hidden" htmlFor="research-question">
        {hasResult ? ui('新问题', 'New question') : ui('研究问题', 'Your research question')}
      </label>
      <textarea
        id="research-question"
        name="question"
        autoComplete="off"
        ref={inputRef}
        value={question}
        onChange={(event) => editQuestion(event.target.value)}
        placeholder={hasResult ? ui('新问题…', 'New question…') : ui('输入市场问题、股票代码或研究指令…', 'Market, ticker or research topic…')}
        maxLength={2000}
        disabled={running}
        rows={2}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing && !coarsePointer()) {
            event.preventDefault();
            onStart();
          }
        }}
      />
      {chartContext && (
        <span className="rw-context-chip">
          {ui('已附带图表上下文', 'Chart context attached')}
          <button type="button" aria-label={ui('移除图表上下文', 'Remove chart context')} onClick={() => setChartContext(null)} disabled={running}>
            <X size={12} aria-hidden="true" />
          </button>
        </span>
      )}
      <div className="rw-composer-bottom">
        <div className="rw-composer-tools">
          {canResearch && (
            <span className="rw-select-wrap">
              <Select name="provider" value={researchProvider} onValueChange={value => setResearchProvider(value as ResearchProvider)} disabled={running} aria-label={`${providerLabel(researchProvider)} · ${ui('研究连接', 'Research connection')}`}>
                {selectableProviders(researchProvider, capabilities?.localProviders, capabilities?.serverProviders, capabilities !== null).map(id => {
                  const high = id === 'kairo-high' ? capabilities?.serverProviders?.find(isHighProvider) : undefined;
                  const hint = high && (!high.available ? ui('暂不可用', 'Unavailable') : credits?.plan !== 'max' ? 'Max' : '');
                  return <SelectOption key={id} value={id} disabled={Boolean(hint)}>{providerLabel(id)}{hint && <>{' '}<span className="ui-badge">{hint}</span></>}</SelectOption>;
                })}
              </Select>
            </span>
          )}
          <label className="rw-symbol-control" htmlFor="research-symbol">
            <span>{ui('标的', 'Symbol')}</span>
            <input
              id="research-symbol"
              name="symbol"
              autoComplete="off"
              spellCheck={false}
              ref={symbolRef}
              value={symbol}
              onChange={(event) => changeSymbol(event.target.value)}
              maxLength={24}
              placeholder={ui('可选', 'Optional')}
              disabled={running}
              aria-label={ui('股票代码（可选）', 'Stock symbol (optional)')}
              aria-invalid={!!symbolError}
              aria-describedby={symbolError ? 'research-symbol-error' : undefined}
            />
          </label>
        </div>
        <div className="rw-composer-submit">
          <span className="rw-key-hint">
            {question.length > 1800 ? `${question.length}/2000` : compact || coarsePointer() ? '' : ui('Enter 发送', 'Enter to send')}
          </span>
          {running ? (
            <button
              className={`rw-send rw-stop${home ? ' motion-press' : ''}`}
              key="stop"
              type="button"
              onClick={(event) => {
                event.preventDefault();
                event.stopPropagation();
                stopResearch();
              }}
              aria-label={ui('停止研究', 'Stop research')}
            >
              <Square size={15} fill="currentColor" aria-hidden="true" />
            </button>
          ) : (
            <button
              key="start"
              className={`rw-send${home ? ' motion-press' : ''}`}
              type="submit"
              disabled={!question.trim() || sendBlocked}
              title={configurationLabel}
              aria-describedby={sendBlocked ? 'research-config-state' : undefined}
              aria-label={ui('开始研究', 'Start research')}
            >
              <ArrowUp size={20} aria-hidden="true" />
            </button>
          )}
        </div>
      </div>
      {(sendBlocked || (!compact && researchProvider === 'server' && capabilityError && !capabilities)) && (
        <p id="research-config-state" className="rw-config-state" role="status">
          {configurationLabel}
          {byokMissing && <button type="button" onClick={() => window.dispatchEvent(new CustomEvent('kairo:open-settings', { detail: { section: 'model' } }))}>{ui('打开设置 · 模型', 'Open Settings · Model')}</button>}
        </p>
      )}
      {symbolError && <p id="research-symbol-error" className="rw-symbol-error" role="alert">{symbolError}</p>}
      {mentionNote && <p className="rw-symbol-note" role="status">{ui(`已按问题中的 ${mentionNote} 研究`, `Researching ${mentionNote} from your question`)}</p>}
      {mentionChoices.length > 1 && (
        <div className="rw-symbol-choice" role="alert">
          <span>{ui(`问题里提到了 ${mentionChoices.slice(0, -1).join(ui('、', ', '))} 和 ${mentionChoices[mentionChoices.length - 1]}，请选择标的`, `Your question mentions ${mentionChoices.slice(0, -1).join(', ')} and ${mentionChoices[mentionChoices.length - 1]}. Choose a symbol.`)}</span>
          {mentionChoices.map(item => <button key={item} type="button" onClick={() => { changeSymbol(item); symbolRef.current?.focus(); }}>{item}</button>)}
        </div>
      )}
    </form>
  );
}
