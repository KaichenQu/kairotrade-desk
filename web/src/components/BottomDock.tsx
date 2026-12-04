import { useState } from 'react';
import { ArrowDownRight, ArrowUpRight } from 'lucide-react';
import { t, ui } from '../i18n';
import StateLine from './ui/StateLine';

interface DockLog {
  time: string;
  msg: string;
  type: 'ok' | 'info' | 'warn' | 'err' | 'sys';
}

interface SignalHistoryItem {
  time: string;
  type: 'buy' | 'sell';
  reason: string;
  manual?: boolean;
}

interface BottomDockProps {
  logs: DockLog[];
  reasoning: string;
  signalHistory: SignalHistoryItem[];
}

const SvgUp = () => <ArrowUpRight size={11} strokeWidth={1.7} />;
const SvgDown = () => <ArrowDownRight size={11} strokeWidth={1.7} />;

const TABS = [
  { id: 'log', label: () => t('dockLog') },
  { id: 'reasoning', label: () => t('dockReasoning') },
  { id: 'history', label: () => t('dockHistory') },
] as const;
type DockTab = (typeof TABS)[number]['id'];
const emptyText = () => ui('暂无记录', 'No entries yet');
const logTag = (type: DockLog['type']) =>
  ({ ok: ui('完成', 'Done'), info: ui('信息', 'Info'), warn: ui('提示', 'Notice'), err: ui('错误', 'Error'), sys: ui('过程', 'Process') })[type];

export function BottomDock({ logs, reasoning, signalHistory }: BottomDockProps) {
  const [activeTab, setActiveTab] = useState<DockTab>('log');

  return (
    <div className="dock">
      <div
        className="dock-tabs"
        role="tablist"
        aria-label={ui('研究过程', 'Research process')}
        onKeyDown={(event) => {
          const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0;
          if (!step) return;
          event.preventDefault();
          const next = TABS[(TABS.findIndex((tab) => tab.id === activeTab) + step + TABS.length) % TABS.length].id;
          setActiveTab(next);
          document.getElementById(`dock-tab-${next}`)?.focus();
        }}
      >
        {TABS.map((tab) => (
          <button
            key={tab.id}
            id={`dock-tab-${tab.id}`}
            role="tab"
            aria-selected={activeTab === tab.id}
            aria-controls={`dock-pane-${tab.id}`}
            tabIndex={activeTab === tab.id ? 0 : -1}
            className={`dock-tab ${activeTab === tab.id ? 'active' : ''}`}
            onClick={() => setActiveTab(tab.id)}
          >
            {tab.label()}
          </button>
        ))}
      </div>

      <div className="dock-body">
        {activeTab === 'log' && (
          <div id="dock-pane-log" role="tabpanel" aria-labelledby="dock-tab-log" className="dock-pane divide-y divide-border">
            {logs.length === 0 ? (
              <StateLine kind="empty">{emptyText()}</StateLine>
            ) : (
              logs.map((log, i) => (
                <div key={i} className="lr hover:bg-muted/50">
                  <span className="lr-time tabular-nums">{log.time}</span>
                  <span className={`lr-tag ${log.type}`}>{logTag(log.type)}</span>
                  <span className="lr-msg">{log.msg}</span>
                </div>
              ))
            )}
          </div>
        )}

        {activeTab === 'reasoning' && (
          <div id="dock-pane-reasoning" role="tabpanel" aria-labelledby="dock-tab-reasoning" className="dock-pane reasoning-pane">
            {reasoning ? (
              <pre className="reasoning-text">{reasoning}</pre>
            ) : (
              <StateLine kind="empty">{emptyText()}</StateLine>
            )}
          </div>
        )}

        {activeTab === 'history' && (
          <div id="dock-pane-history" role="tabpanel" aria-labelledby="dock-tab-history" className="dock-pane divide-y divide-border">
            {signalHistory.length === 0 ? (
              <StateLine kind="empty">{emptyText()}</StateLine>
            ) : (
              signalHistory.map((sig, i) => (
                <div key={i} className="lr hover:bg-muted/50">
                  <span className="lr-time tabular-nums">{sig.time}</span>
                  <span className={`sig-tag-${sig.type === 'buy' ? 'buy' : 'sell'}`}>
                    {sig.type === 'buy' ? <SvgUp /> : <SvgDown />}
                    {sig.type === 'buy' ? ui(' 偏多', ' Bullish') : ui(' 偏空', ' Bearish')}
                  </span>
                  <span className="lr-msg">{sig.reason}</span>
                </div>
              ))
            )}
          </div>
        )}
      </div>
    </div>
  );
}
