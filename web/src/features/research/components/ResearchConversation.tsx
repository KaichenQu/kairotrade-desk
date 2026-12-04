import type { ReactNode } from 'react';
import { Check, CheckCheck, CircleAlert, Copy, LoaderCircle, RefreshCw } from 'lucide-react';
import ResearchAnswer from '../../../components/ResearchAnswer';
import type { ActiveResearch } from '../../../lib/researchRun';
import { getLang, ui } from '../../../i18n';
import StateLine from '../../../components/ui/StateLine';
import PageHeader from '../../../components/ui/PageHeader';
import ComposerDock from '../../../components/ui/ComposerDock';
import { Button } from '../../../components/ui/button';

interface Props {
  active: ActiveResearch;
  running: boolean;
  copied: boolean;
  onCopy: () => void;
  onRerun: () => void;
  composer: ReactNode;
  /** Page-header actions: recent research and new research. */
  toolbar: ReactNode;
  /** Recent research as the thread's left column (1280 and up); below that the history dialog is the sheet. */
  recent?: ReactNode;
}

// The research page with a result: a reading column with the question as its title, a one-line progress, the answer,
// notes in a collapsible row, and the follow-up composer docked at the bottom.
export default function ResearchConversation({ active, running, copied, onCopy, onRerun, composer, toolbar, recent }: Props) {
  const tone = running ? 'accent' : active.status === 'complete' ? 'done' : active.status === 'stopped' ? 'warn' : 'danger';
  return (
    <div className={`rw-thread${recent ? ' has-recent' : ''}`}>
    {recent}
    <section className="rw-conversation" aria-label={ui('研究结果', 'Research results')}>
      <div className="rw-question">
        <PageHeader title={active.question} actions={toolbar} />
      </div>
      <article className="rw-answer">
        <div className="rw-answer-head">
          <h2 className="ui-visually-hidden">{ui('研究', 'Research')}</h2>
          <span className="rw-status" data-tone={tone}>
            {running ? <LoaderCircle size={13} className="rw-spinner" aria-hidden="true" /> : active.status === 'complete' ? <Check size={13} aria-hidden="true" /> : <CircleAlert size={13} aria-hidden="true" />}
            <span>
              {running
                ? ui('正在读取研究上下文', 'Connecting research context')
                : active.status === 'complete'
                  ? ui('研究完成', 'Research complete')
                  : active.status === 'stopped'
                    ? ui('研究已停止', 'Research stopped')
                    : ui('研究中断', 'Research interrupted')}
            </span>
          </span>
          {/* Progress rides on the same line: finished steps quiet, the current one in the accent. */}
          {running && active.phases.length > 0 && (
            <ol className="rw-phases" aria-label={ui('研究进度', 'Research progress')}>
              {active.phases.map((item, index) => (
                <li key={item.phase} className={index === active.phases.length - 1 ? 'is-current' : ''}>
                  {getLang() === 'en' ? ({ context: 'Collecting research context', analysis: 'Analyzing available information', complete: 'Research complete' } as Record<string, string>)[item.phase] || item.message : item.message}
                </li>
              ))}
            </ol>
          )}
        </div>

        {active.answer ? (
          <div className="rw-answer-text">
            <ResearchAnswer text={active.answer} chart={active.chart} complete={active.status === 'complete'} />
            {running && <span className="rw-stream-cursor" aria-hidden="true" />}
          </div>
        ) : (
          running && (
            <StateLine kind="loading">{ui('正在生成研究内容', 'Generating research')}</StateLine>
          )
        )}
        {/* Warnings were always shown, so the row starts open. */}
        {active.warnings.length > 0 && (
          <details className="rw-notes" open>
            <summary><CircleAlert size={13} aria-hidden="true" />{ui('提示', 'Notes')} <span>{active.warnings.length}</span></summary>
            {active.warnings.map((warning) => <p className="rw-warning" key={warning}>{warning}</p>)}
          </details>
        )}
        {active.error && (
          <StateLine kind="error" action={active.noRetry ? undefined : { label: ui('重新运行', 'Retry'), onClick: () => onRerun() }}>
            {`${ui('研究暂未完成：', 'Research incomplete: ')}${active.error}${active.errorId ? ui(`（错误编号 ${active.errorId}）`, ` (Error ID ${active.errorId})`) : ''}`}
          </StateLine>
        )}
        {active.answer && (
          <div className="rw-answer-actions">
            {/* Icons carry these two; the name stays as the accessible name and the tooltip. */}
            <Button type="button" variant="ghost" size="icon" onClick={() => onCopy()} aria-label={copied ? ui('已复制', 'Copied') : ui('复制', 'Copy')} title={copied ? ui('已复制', 'Copied') : ui('复制', 'Copy')}>
              {copied ? <CheckCheck size={15} aria-hidden="true" /> : <Copy size={15} aria-hidden="true" />}
            </Button>
            <Button type="button" variant="ghost" size="icon" disabled={running} onClick={() => onRerun()} aria-label={ui('重新研究', 'Run again')} title={ui('重新研究', 'Run again')}>
              <RefreshCw size={15} aria-hidden="true" />
            </Button>
          </div>
        )}
      </article>
      <ComposerDock><div className="rw-follow-up">{composer}</div></ComposerDock>
    </section>
    </div>
  );
}
