import { useEffect, useRef, useState } from 'react';
import { ArrowLeftRight, Plus, X } from 'lucide-react';
import { fetchBars } from '../lib/api';
import { normalizeChartBar } from '../lib/chartData';
import { compareHistory, type CompareHistory } from '../lib/marketCompare';
import { ui } from '../i18n';
import { Dialog } from './ui/Dialog';
import { Button } from './ui/button';
import { Segmented } from './ui/Segmented';
import '../styles/market-compare.css';

// Apple blue, purple and yellow families, each at least 3:1 on both themes' grounds.
const COLORS = ['#0a84ff', '#af52de', '#ab8900'];

export default function MarketCompare() {
  const [open, setOpen] = useState(false);
  const [symbols, setSymbols] = useState(['NVDA', 'SPY']);
  const [histories, setHistories] = useState<CompareHistory[]>([]);
  const [sessions, setSessions] = useState(63);
  const [hover, setHover] = useState<number | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const request = useRef<AbortController | null>(null);
  useEffect(() => {
    if (open) void run(); // the prefilled pair compares once on open; later runs come from the button
    return () => request.current?.abort();
  }, [open]);
  const close = () => {
    request.current?.abort();
    setLoading(false);
    setOpen(false);
  };
  async function run() {
    const selected = symbols.map(value => value.trim().toUpperCase());
    if (selected.some(value => !/^[A-Z][A-Z0-9.-]{0,19}$/.test(value)) || new Set(selected).size !== selected.length) {
      setHistories([]); // an invalid edit must not leave the dialog locked by stale results
      setError(ui('输入不同的股票代码', 'Enter distinct stock symbols'));
      return;
    }
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    setError('');
    try {
      const next = await Promise.all(selected.map(async symbol => {
        const response = await fetchBars(symbol, 'US', '1d', 180, controller.signal);
        const bars = response.bars.map(normalizeChartBar).filter(bar => bar !== null);
        return { symbol, bars, source: response.source, delayed: response.delayed, asOf: response.asOf };
      }));
      if (controller.signal.aborted) return;
      if (!compareHistory(next, sessions).length) throw new Error(ui('共同交易日不足', 'Not enough common trading days'));
      setHistories(next);
      setSymbols(selected);
      setHover(null);
    } catch (failure) {
      if (!controller.signal.aborted) {
        setHistories([]); // the old chart must not sit under the new error
        setError(failure instanceof Error ? failure.message : ui('行情暂不可用', 'Market data unavailable'));
      }
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }
  // Edited symbols that were never compared must not vanish on a stray click or Esc.
  const dirty = histories.length > 0 && symbols.map(value => value.trim().toUpperCase()).join() !== histories.map(item => item.symbol).join();
  const series = compareHistory(histories, sessions);
  const points = series.flatMap(item => item.points);
  const min = Math.min(100, ...points.map(point => point.value));
  const max = Math.max(100, ...points.map(point => point.value));
  const padding = Math.max(1, (max - min) * 0.12);
  const low = min - padding, high = max + padding;
  const x = (index: number) => 44 + index / Math.max(1, (series[0]?.points.length || 1) - 1) * 620;
  const y = (value: number) => 20 + (high - value) / (high - low) * 230;
  const active = hover === null ? (series[0]?.points.length || 1) - 1 : hover;
  return <>
    <Button variant="outline" onClick={() => setOpen(true)}><ArrowLeftRight size={15} />{ui('标的对比', 'Compare')}</Button>
    <Dialog open={open} onClose={close} title={ui('标的对比', 'Compare symbols')} size="lg" dismissible={!dirty} className="market-compare-dialog">
      <form onSubmit={event => { event.preventDefault(); void run(); }} className="market-compare-form">
        <div>{symbols.map((symbol, index) => <label key={index}><span>{ui('标的', 'Symbol')} {index + 1}{index === 2 && <Button type="button" variant="ghost" size="icon" aria-label={ui('移除第三个标的', 'Remove third symbol')} onClick={() => setSymbols(previous => previous.slice(0, 2))}><X size={12} /></Button>}</span><input aria-label={`${ui('对比标的', 'Compare symbol')} ${index + 1}`} value={symbol} maxLength={20} autoCapitalize="characters" spellCheck={false} onChange={event => setSymbols(previous => previous.map((value, i) => i === index ? event.target.value : value))} /></label>)}
          {symbols.length < 3 && <Button type="button" variant="outline" size="icon" aria-label={ui('添加对比标的', 'Add comparison symbol')} onClick={() => setSymbols(previous => [...previous, ''])}><Plus size={18} /></Button>}
        </div>
        <Button type="submit" aria-busy={loading}><ArrowLeftRight size={16} />{ui('对比', 'Compare')}</Button>
      </form>
      {error && <p className="market-compare-error" role="alert">{error}</p>}
      {series.length > 0 ? <section className="market-compare-result" aria-label={ui('对比结果', 'Comparison results')}>
        <div className="market-compare-periods"><Segmented label={ui('区间', 'Range')} size="sm" value={String(sessions)} onChange={value => { setSessions(Number(value)); setHover(null); }} items={[{ value: '21', label: ui('1月', '1M') }, { value: '63', label: ui('3月', '3M') }, { value: '126', label: ui('6月', '6M') }]} /></div>
        <div className="market-compare-chart"><svg viewBox="0 0 720 280" role="img" aria-label={ui('区间涨跌幅对比图', 'Relative performance chart')} onPointerLeave={() => setHover(null)} onPointerMove={event => { const rect = event.currentTarget.getBoundingClientRect(); setHover(Math.max(0, Math.min(series[0].points.length - 1, Math.round(((event.clientX - rect.left) / rect.width * 720 - 44) / 620 * (series[0].points.length - 1))))); }}>
          {[low, (low + high) / 2, high].map(value => <g key={value}><line x1="44" x2="664" y1={y(value)} y2={y(value)} className="compare-grid" /><text x="710" y={y(value) + 4} textAnchor="end">{(value - 100).toFixed(1)}%</text></g>)}
          <line x1="44" x2="664" y1={y(100)} y2={y(100)} className="compare-baseline" />
          {series.map((item, i) => <path key={item.symbol} d={item.points.map((point, index) => `${index ? 'L' : 'M'}${x(index).toFixed(2)},${y(point.value).toFixed(2)}`).join(' ')} fill="none" stroke={COLORS[i]} strokeWidth="2" />)}
          {hover !== null && <line x1={x(active)} x2={x(active)} y1="20" y2="250" className="compare-baseline" />}
          <text x="44" y="274">{series[0].points[0].day}</text><text x="664" y="274" textAnchor="end">{series[0].points[series[0].points.length - 1]?.day}</text>
        </svg></div>
        <div className="market-compare-date">{series[0].points[active]?.day}</div>
        <table><thead><tr><th>{ui('标的', 'Symbol')}</th><th>{ui('区间表现', 'Performance')}</th><th title={ui('按区间收盘价计算', 'Calculated from closing prices')}>{ui('最大回撤', 'Max drawdown')}</th></tr></thead><tbody>{series.map((item, index) => { const value = (item.points[active]?.value || 100) - 100; return <tr key={item.symbol}><th><i style={{ background: COLORS[index] }} />{item.symbol}</th><td className={value >= 0 ? 'compare-up' : 'compare-down'}>{value > 0 ? '+' : ''}{value.toFixed(2)}%</td><td>{item.maxDrawdown.toFixed(2)}%</td></tr>; })}</tbody></table>
        {histories.some(item => item.delayed) && <footer><span>{ui('延迟行情', 'Delayed')}</span></footer>}
      </section> : <div className="market-compare-empty">{ui('选择标的，比较区间表现', 'Choose symbols to compare performance')}</div>}
    </Dialog>
  </>;
}
