import { PageHeader } from "./ui/PageHeader";
import { Section } from "./ui/Section";
import { ArrowLeft, ChevronDown } from 'lucide-react';
import { useEffect } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { ui } from '../i18n';
import '../styles/price-action.css';

const METHODS = [
  { id: 4, file: 'acceptance', title: () => ui('突破接受', 'Acceptance'), text: () => ui('边界外连续收盘，随后观察回测。', 'Consecutive closes beyond a boundary; watch the retest.'), limit: () => ui('最后两根收盘与参考高点、参考低点比较；收盘回到区间内，就不再算站在区间外。', 'Compare the last two closes with the reference high and reference low. A close inside cancels the outside-hold observation.') },
  { id: 5, file: 'failed-breakout', title: () => ui('突破收回', 'Failed breakout'), text: () => ui('前柱在边界外，后柱收回区间。', 'An outside close is followed by a close back inside.'), limit: () => ui('只标记突破没有站稳；再次越界且有跟随时重新判断，不自动推出反向交易。', 'Marks a failure to hold outside. Reassess on renewed follow-through; this does not imply a reverse trade.') },
  { id: 7, file: 'signal-followthrough', title: () => ui('信号跟随', 'Follow-through'), text: () => ui('信号之后，核对下一根的收盘。', 'Check the next close after the signal bar.'), limit: () => ui('信号柱的方向、实体占比与收盘位置提供线索；后柱越过信号柱高低才记录跟随证据。', 'Direction, body size and close location describe the signal; a subsequent close beyond its extreme provides follow-through evidence.') },
  { id: 8, file: 'candle-pressure', title: () => ui('蜡烛压力', 'Candle pressure'), text: () => ui('实体看推进，影线看拒绝，重叠看分歧。', 'Bodies show progress, wicks rejection, overlap disagreement.'), limit: () => ui('连续同向实体只是当前窗口的价格证据；影线与重叠不能证明订单流或真实资金方向。', 'Consecutive bodies describe this price window. Wicks and overlap do not establish order flow or capital direction.') },
  { id: 10, file: 'range-location', title: () => ui('区间位置', 'Range location'), text: () => ui('先看边缘，再判断突破或收回。', 'Locate price before judging a breakout or re-entry.'), limit: () => ui('位置 =（最新收盘 − 参考下沿）/（参考上沿 − 参考下沿）；低于 0 或高于 1 表示区间外，内部两端各 20% 为边缘。', 'Position = (latest close − range low) / (range high − range low). Values outside 0–1 are beyond the range; the outer 20% marks each edge.') },
];

export default function PriceActionMethods() {
  const { hash } = useLocation();
  useEffect(() => {
    const target = /^#case-\d+$/.test(hash) ? document.getElementById(hash.slice(1)) : null;
    if (!target) return;
    target.querySelector('details')?.setAttribute('open', '');
    target.scrollIntoView({ block: 'start' });
    target.focus({ preventScroll: true });
  }, [hash]);
  return <main className="pa-methods">
    <PageHeader actions={<Link to="/desk"><ArrowLeft size={16} aria-hidden="true" />{ui('图表', 'Chart')}</Link>} />
    {/* A reading column; from 1180 the case list is a sticky left column. It follows the cases in the DOM so Tab
        goes from the chart link straight into the first case. */}
    <div className="pa-layout">
      <div className="pa-method-grid">{METHODS.map(method => <article id={`case-${method.id}`} key={method.id} tabIndex={-1}>
        <Section variant="region" title={method.title()}>
        <p>{method.text()}</p>
        <figure><img src={`/price-action/diagrams/${method.file}.svg`} width={480} height={220} loading="lazy" alt={method.title()} /></figure>
        <details><summary className="ui-disclosure">{ui('判断口径', 'Method details')}<ChevronDown size={14} aria-hidden="true" /></summary><p>{method.limit()}</p></details></Section>
      </article>)}</div>
      <nav className="pa-toc" aria-label={ui('案例', 'Cases')}>
        <ol>{METHODS.map(method => <li key={method.id}><Link to={{ hash: `#case-${method.id}` }} aria-current={hash === `#case-${method.id}` ? 'location' : undefined}>{method.title()}</Link></li>)}</ol>
      </nav>
    </div>
  </main>;
}
