import { Link } from 'react-router-dom';
import { ui } from '../../i18n';
import Section from '../../components/ui/Section';
import StateLine from '../../components/ui/StateLine';
import { useAccountAccess } from '../../lib/accountAccess';
import { Legend, ScanTable } from './ScanTable';
import { useScan } from './useScan';

// Home: the latest run's first five rows. A guest, or a scan that is not live yet, leaves the block out.
export default function StrategiesBlock() {
  const { authenticated } = useAccountAccess();
  const { state, retry } = useScan(null, authenticated);
  if (!authenticated || state.kind === 'unavailable') return null;
  const rows = state.kind === 'ready' ? state.run.candidates.slice(0, 5) : [];
  return <Section variant="plain" title={ui('策略', 'Strategies')} actions={<>
    {rows.length > 0 && <Legend />}
    <Link className="ui-button ui-button-ghost ui-button-sm" to="/strategies/scan">{ui('全部', 'All')}</Link>
  </>}>
    {state.kind === 'loading' && <StateLine kind="loading">{ui('正在加载 Scan', 'Loading the scan')}</StateLine>}
    {state.kind === 'error' && <StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: retry }}>{ui('Scan 加载失败', 'The scan failed to load')}</StateLine>}
    {state.kind === 'ready' && (rows.length
      ? <>
        <ScanTable rows={rows} compact />
        <p className="scan-note">{ui('非投资建议', 'Not investment advice')}</p>
      </>
      : <StateLine kind="empty">{ui('当日没有候选', 'No candidates on this day')}</StateLine>)}
  </Section>;
}
