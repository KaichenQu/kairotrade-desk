import { lazy, Suspense, useId } from 'react';
import { Clock3, LineChart, Plug, RefreshCw, Sparkles } from 'lucide-react';
import { Button } from '../../../components/ui/button';
import type { ResearchCapabilities } from '../../../lib/research';
import { ui } from '../../../i18n';
import StateLine from '../../../components/ui/StateLine';

const BrokerConnections = lazy(() => import('../../../components/BrokerConnections'));

interface Props {
  capabilities: ResearchCapabilities | null;
  capabilityError: string;
  checking: boolean;
  canResearch: boolean;
  locale: string;
  checkConnections: () => Promise<void>;
}

// /connections: broker connections (lazy) and the research services' configuration status.
export default function ConnectionsView({ capabilities, capabilityError, checking, canResearch, locale, checkConnections }: Props) {
  const titleId = useId();
  return (
    <section className="rw-page-content">
      <Suspense fallback={<StateLine kind="loading">{ui('正在加载券商连接…', 'Loading broker connections…')}</StateLine>}><BrokerConnections /></Suspense>
      <section className="rw-connection-group" aria-labelledby={titleId}>
      <header className="rw-connection-group-head">
        <h2 id={titleId}>{ui('研究服务', 'Research services')}</h2>
        {canResearch && (
          <Button type="button" variant="ghost" size="sm" aria-busy={checking} onClick={() => void checkConnections()}>
            {!checking && <RefreshCw size={13} aria-hidden="true" />}
            {checking ? ui('检查中', 'Checking') : ui('重新检查', 'Check again')}
          </Button>
        )}
      </header>
      {capabilityError && <StateLine kind="error">{capabilityError}</StateLine>}
      <div className="rw-connection-list">
        {capabilities?.connections.map((item) => {
          const modelService = /ai|llm|model/i.test(item.id);
          const connected = ['connected', 'available', 'ready', 'healthy', 'ok'].includes(
            item.status,
          );
          const statusLabel: Record<string, string> = {
            connected: ui('已连接', 'Connected'),
            available: ui('连接正常', 'Reachable'),
            configured: ui('已配置', 'Configured'),
            ready: ui('服务就绪', 'Ready'),
            healthy: ui('连接正常', 'Reachable'),
            ok: ui('连接正常', 'Reachable'),
            checking: ui('检查中', 'Checking'),
            unknown: ui('待检查', 'Not checked'),
            unavailable: ui('无法连接','Unreachable'),
            unsupported: ui('尚未接入', 'Not integrated'),
            unconfigured: ui('未配置', 'Not configured'),
            disconnected: ui('未连接', 'Disconnected'),
            local: ui('本地记录', 'Local records'),
          };
          return (
            <article className="rw-connection" key={item.id}>
              <span className="rw-connection-icon" aria-hidden="true">
                {modelService ? (
                  <Sparkles size={18} />
                ) : /trading/i.test(item.id) ? (
                  <LineChart size={18} />
                ) : (
                  <Plug size={18} />
                )}
              </span>
              <div className="rw-connection-copy">
                <h3>{({ model: ui('研究模型', 'Research model'), yahoo: ui('历史行情', 'Historical data'), tradingview: ui('行情服务', 'Market data service'), finnhub: ui('新闻服务', 'News service'), sec: ui('官方申报', 'Official filings'), bls: ui('宏观数据', 'Economic data') } as Record<string, string>)[item.id] || ui('数据服务', 'Data service')}</h3>
                {modelService && capabilities.model && (
                  <span className="rw-model-label">
                    kairo-low
                  </span>
                )}
              </div>
              <div className="rw-connection-meta">
                <span className={`rw-connection-status${connected ? ' is-connected' : ''}`}>
                  {statusLabel[item.status] || '—'}
                </span>
              </div>
            </article>
          );
        })}
        {checking && !capabilities && <StateLine kind="loading">{ui('正在检查已配置的连接…', 'Checking configured connections…')}</StateLine>}
        {!checking && !capabilities && !capabilityError && <StateLine kind="empty">{canResearch ? ui('暂无连接状态', 'No connection status available') : ui('登录后查看服务状态', 'Sign in to view service status')}</StateLine>}
      </div>
      <div className="rw-connections-footer">
        {canResearch ? <>
          {capabilities?.checkedAt && <span><Clock3 size={13} aria-hidden="true" />{`${ui('检查时间：', 'Checked: ')}${new Date(capabilities.checkedAt).toLocaleString(locale)}`}</span>}
        </> : <span><Clock3 size={13} aria-hidden="true" />{ui('登录后检查', 'Sign in to check')}</span>}
      </div>
      </section>
    </section>
  );
}
