import { Select, SelectOption } from "./ui/Select";
import { Fragment, useEffect, useId, useMemo, useRef, useState } from 'react';
import Dialog from './ui/Dialog';
import { useOverlayActive } from './ui/OverlayPresence';
import { Button } from './ui/button';
import Segmented from './ui/Segmented';
import StateLine from './ui/StateLine';
import { createPortal } from 'react-dom';
import { ArrowRight, ChevronDown, Plus, Trash2, X } from 'lucide-react';
import { getLang, ui } from '../i18n';
import { useAccountAccess } from '../lib/accountAccess';
import { apiJSON } from '../lib/apiOrigin';
import { formatUsd, futuresContract } from '../lib/futuresContracts';
import { gammaByStrike, nearStrikeRows, type IndicativeOptionChain, type IndicativeOptionContract } from '../lib/optionGamma';
import { evaluateOptionPayoff, type OptionLeg, type OptionPayoffResult } from '../lib/optionPayoff';
import '../styles/options-workbench.css';

export interface OptionsWorkbenchProps {
  symbol?: string;
  spot?: number;
  onClose: () => void;
}

type DraftLeg = { type: OptionLeg['type']; side: OptionLeg['side']; strike: string; premium: string; quantity: string };
type Template = 'call' | 'put' | 'bull-call' | 'bear-put' | 'bull-put' | 'bear-call' | 'condor' | 'custom';
const MANUAL_ONLY = new Error('Option chain is not available for this account');
// A text field keeps one ISO format in every locale; the native date control follows the browser language, not the app language.
const expiryInput = (props: { id?: string; value: string; onChange: (value: string) => void }) =>
  <input {...(props.id ? { id: props.id } : {})} type="text" inputMode="numeric" required pattern="\d{4}-\d{2}-\d{2}" maxLength={10} placeholder={ui('年-月-日', 'YYYY-MM-DD')} title={ui('格式：2026-12-18', 'Format: 2026-12-18')} value={props.value} onChange={event => props.onChange(event.target.value)} />;
const draftLeg = (type: OptionLeg['type'] = 'call', side: OptionLeg['side'] = 'buy', strike = ''): DraftLeg => ({ type, side, strike, premium: '', quantity: '1' });

function templateLegs(template: Template): DraftLeg[] {
  switch (template) {
    case 'put': return [draftLeg('put')];
    case 'bull-call': return [draftLeg('call', 'buy'), draftLeg('call', 'sell')];
    case 'bear-put': return [draftLeg('put', 'buy'), draftLeg('put', 'sell')];
    case 'bull-put': return [draftLeg('put', 'sell'), draftLeg('put', 'buy')];
    case 'bear-call': return [draftLeg('call', 'sell'), draftLeg('call', 'buy')];
    case 'condor': return [draftLeg('put', 'buy'), draftLeg('put', 'sell'), draftLeg('call', 'sell'), draftLeg('call', 'buy')];
    default: return [draftLeg()];
  }
}

function money(value: number) {
  return new Intl.NumberFormat(getLang() === 'zh' ? 'zh-CN' : 'en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 2 }).format(Math.abs(value) < 1e-8 ? 0 : value);
}
function price(value: number) {
  return new Intl.NumberFormat(getLang() === 'zh' ? 'zh-CN' : 'en-US', { maximumFractionDigits: 4 }).format(value);
}
function quoteAge(timestamp: string) {
  const age = Date.now() - Date.parse(timestamp);
  if (!Number.isFinite(age)) return '';
  const minutes = Math.max(0, Math.floor(age / 60000));
  if (minutes < 1) return ui('刚刚', 'just now');
  if (minutes < 60) return ui(`${minutes} 分钟前`, `${minutes} min ago`);
  return new Intl.DateTimeFormat(getLang() === 'zh' ? 'zh-CN' : 'en-US', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(new Date(timestamp));
}
function compactAmount(value: number) {
  return new Intl.NumberFormat(getLang() === 'zh' ? 'zh-CN' : 'en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(value);
}

function PayoffChart({ result, target }: { result: OptionPayoffResult; target: number }) {
  const id = useId().replace(/:/g, '');
  const width = 640, height = 208, left = 62, right = 20, top = 18, bottom = 32;
  const values = result.points.map(point => point.profit);
  const low = Math.min(0, ...values), high = Math.max(0, ...values);
  const padding = Math.max((high - low) * .12, 1);
  const min = low - padding, max = high + padding;
  const x = (value: number) => left + value / result.domain.max * (width - left - right);
  const y = (value: number) => top + (max - value) / (max - min) * (height - top - bottom);
  const zero = y(0);
  const line = result.points.map((point, index) => `${index ? 'L' : 'M'}${x(point.price)},${y(point.profit)}`).join(' ');
  const area = `${line} L${x(result.domain.max)},${zero} L${left},${zero} Z`;
  return <svg className="ow-chart" viewBox={`0 0 ${width} ${height}`} role="img" aria-label={ui('到期损益图', 'Expiration payoff chart')}>
    <title>{ui(`到期损益，目标价 ${price(target)}，${money(result.targetProfit)}`, `Expiration payoff, target ${price(target)}, ${money(result.targetProfit)}`)}</title>
    <defs><clipPath id={`${id}-up`}><rect x={left} y={top} width={width - left - right} height={Math.max(0, zero - top)} /></clipPath><clipPath id={`${id}-down`}><rect x={left} y={zero} width={width - left - right} height={height - bottom - zero} /></clipPath></defs>
    {[low, high].filter((value, index, all) => index === 0 || value !== all[0]).map(value => <g key={value}><line className="ow-grid" x1={left} x2={width - right} y1={y(value)} y2={y(value)} /><text x={left - 9} y={y(value) + 4} textAnchor="end">{price(value)}</text></g>)}
    <line className="ow-zero" x1={left} x2={width - right} y1={zero} y2={zero} />
    <path d={area} className="ow-area-up" clipPath={`url(#${id}-up)`} /><path d={area} className="ow-area-down" clipPath={`url(#${id}-down)`} />
    <path d={line} className="ow-line ow-line-up" clipPath={`url(#${id}-up)`} /><path d={line} className="ow-line ow-line-down" clipPath={`url(#${id}-down)`} />
    <line className="ow-target" x1={x(target)} x2={x(target)} y1={top} y2={height - bottom} /><circle cx={x(target)} cy={y(result.targetProfit)} r="4" className={result.targetProfit >= 0 ? 'ow-point-up' : 'ow-point-down'} />
    {[0, result.domain.max / 2, result.domain.max].map(value => <text key={value} x={x(value)} y={height - 11} textAnchor="middle">{price(value)}</text>)}
  </svg>;
}

export function OptionsWorkbench({ symbol, spot: suppliedSpot, onClose }: OptionsWorkbenchProps) {
  const overlayActive = useOverlayActive();
  const gammaId = useId();
  const chainRequestRef = useRef<{ symbol: string; promise: Promise<IndicativeOptionChain> } | null>(null);
  const { authenticated } = useAccountAccess();
  const initialSpot = Number.isFinite(suppliedSpot) && suppliedSpot! > 0 ? String(suppliedSpot) : '';
  const [spot, setSpot] = useState(initialSpot);
  const [target, setTarget] = useState('');
  const [expiry, setExpiry] = useState('');
  const [fee, setFee] = useState('0');
  const [template, setTemplate] = useState<Template>('call');
  const [mode, setMode] = useState<'simple' | 'custom'>('simple');
  const [contractChosen, setContractChosen] = useState(false);
  const [chainStrikes, setChainStrikes] = useState<string[]>(['']);
  const [selectedChainRow, setSelectedChainRow] = useState<number | null>(null);
  const [manualChain, setManualChain] = useState(false);
  const [showAllStrikes, setShowAllStrikes] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const [selectedLiveContract, setSelectedLiveContract] = useState('');
  const [chain, setChain] = useState<IndicativeOptionChain | null>(null);
  const [chainLoading, setChainLoading] = useState(false);
  const [manualOnly, setManualOnly] = useState(false);
  const [legs, setLegs] = useState<DraftLeg[]>(() => [draftLeg('call', 'buy')]);
  const [result, setResult] = useState<OptionPayoffResult | null>(null);
  const [error, setError] = useState('');
  const [comparisons, setComparisons] = useState<{ name: string; target: number; expiry: string; result: OptionPayoffResult }[]>([]);
  const templates: { id: Template; label: string }[] = [
    { id: 'call', label: ui('买入看涨', 'Long call') }, { id: 'put', label: ui('买入看跌', 'Long put') },
    { id: 'bull-call', label: ui('牛市看涨价差', 'Bull call spread') }, { id: 'bear-put', label: ui('熊市看跌价差', 'Bear put spread') },
    { id: 'bull-put', label: ui('牛市看跌价差', 'Bull put spread') }, { id: 'bear-call', label: ui('熊市看涨价差', 'Bear call spread') },
    { id: 'condor', label: ui('铁鹰', 'Iron condor') }, { id: 'custom', label: ui('自定义组合', 'Custom legs') },
  ];

  useEffect(() => {
    if (!overlayActive) return;
    if (!authenticated || !symbol?.trim()) {
      chainRequestRef.current = null;
      setChain(null);
      setChainLoading(false);
      setManualOnly(false);
      return;
    }
    const requestedSymbol = symbol.trim();
    if (chainRequestRef.current?.symbol !== requestedSymbol) {
      chainRequestRef.current = {
        symbol: requestedSymbol,
        // GET /api/config answers capabilities.optionsChain for the signed-in user; only an explicit false skips the chain request.
        promise: apiJSON<{ capabilities?: { optionsChain?: boolean } }>('/api/config', { cache: 'no-store' }, { signIn: false }).catch(() => undefined)
          .then(config => {
            if (config?.capabilities?.optionsChain === false) throw MANUAL_ONLY;
            // The spot at open picks the strike window server-side; quotes are not refreshed afterwards.
            // apiJSON bounds the wait (20 s), so 读取报价中 cannot stay up when the server never answers.
            return apiJSON<unknown>(`/api/options/chain?${new URLSearchParams(initialSpot ? { symbol: requestedSymbol, spot: initialSpot } : { symbol: requestedSymbol })}`, {}, { signIn: false });
          })
          .then(data => {
            if (!data || typeof data !== 'object') throw new Error('Invalid option chain');
            const candidate = data as Partial<IndicativeOptionChain>;
            if (candidate.indicative !== true || typeof candidate.symbol !== 'string' || typeof candidate.fetchedAt !== 'string' ||
              !Array.isArray(candidate.expirations) || !candidate.expirations.every(date => typeof date === 'string') ||
              !Array.isArray(candidate.contracts) || !candidate.contracts.every(contract => contract && typeof contract.expiration === 'string' &&
                (contract.type === 'call' || contract.type === 'put') && Number.isFinite(contract.strike))) throw new Error('Invalid option chain');
            return candidate as IndicativeOptionChain;
          }),
      };
    }
    let active = true;
    setChainLoading(true);
    chainRequestRef.current.promise
      .then(next => {
        if (!active) return;
        setChain(next);
        setManualOnly(false);
        setExpiry(current => current || next.expirations[0] || '');
      })
      .catch(failure => { if (active) { setChain(null); setManualOnly(failure === MANUAL_ONLY); } })
      .finally(() => { if (active) setChainLoading(false); });
    return () => { active = false; };
  }, [authenticated, symbol, overlayActive]);

  const liveRows = useMemo(() => {
    if (!chain || !expiry) return [];
    const rows = new Map<number, { strike: number; call?: IndicativeOptionContract; put?: IndicativeOptionContract }>();
    for (const contract of chain.contracts) {
      if (contract.expiration !== expiry || !Number.isFinite(contract.strike) || contract.strike <= 0 || (contract.type !== 'call' && contract.type !== 'put')) continue;
      const row = rows.get(contract.strike) || { strike: contract.strike };
      row[contract.type] = contract;
      rows.set(contract.strike, row);
    }
    return [...rows.values()].sort((a, b) => a.strike - b.strike);
  }, [chain, expiry]);
  const showLiveRows = liveRows.length > 0 && !manualChain;
  const spotValue = Number(spot);
  const near = useMemo(() => nearStrikeRows(liveRows, spotValue), [liveRows, spotValue]);
  const hasMoreStrikes = near.rows.length < liveRows.length;
  const expanded = showAllStrikes && hasMoreStrikes;
  const visibleRows = expanded ? liveRows : near.rows;
  // The divider sits before visibleRows[dividerIndex]; the parity fallback has no real spot to mark.
  const dividerIndex = spotValue > 0 ? (expanded ? liveRows.filter(row => row.strike <= spotValue).length : near.spotIndex) : null;
  useEffect(() => {
    const box = scrollRef.current, divider = box?.querySelector('.ow-chain-spot-row');
    if (!expanded || !box || !divider) return;
    const top = divider.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop - box.clientHeight / 2;
    box.scrollTo({ top, behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
  }, [expanded]);
  // Equity multipliers come from the chain's contract data; a futures symbol takes its multiplier from the contract table.
  const future = futuresContract(symbol);
  const premiumLabel = future ? ui('权利金 / 点', 'Premium / point') : ui('权利金 / 股', 'Premium / share');
  const expiryContracts = chain?.contracts.filter(contract => contract.expiration === expiry) || [];
  const standardMultiplier = expiryContracts.length > 0 && expiryContracts.every(contract => contract.multiplier === 100);
  const gammaLevels = useMemo(() => gammaByStrike(chain?.contracts.filter(contract => contract.expiration === expiry) || [], Number(spot)), [chain, expiry, spot]);
  const gammaDisplay = useMemo(() => [...gammaLevels].sort((a, b) => (b.call + b.put) - (a.call + a.put)).slice(0, 9).sort((a, b) => a.strike - b.strike), [gammaLevels]);
  const gammaPeakCall = [...gammaLevels].sort((a, b) => b.call - a.call)[0];
  const gammaPeakPut = [...gammaLevels].sort((a, b) => b.put - a.put)[0];
  const gammaPeakNet = [...gammaLevels].sort((a, b) => Math.abs(b.net) - Math.abs(a.net))[0];
  const gammaMax = Math.max(1, ...gammaDisplay.flatMap(level => [level.call, level.put]));

  function changed() { setResult(null); setError(''); }
  function chooseContract(type: OptionLeg['type'], side: OptionLeg['side'], row: number) {
    const sameContract = selectedChainRow === row && legs[0].type === type && legs[0].side === side;
    setLegs(previous => [{ ...previous[0], type, side, strike: chainStrikes[row], premium: sameContract ? previous[0].premium : '' }]);
    setSelectedChainRow(row);
    setTemplate(side === 'buy' ? type : 'custom');
    setContractChosen(true);
    changed();
  }
  function chooseLiveContract(contract: IndicativeOptionContract, side: OptionLeg['side']) {
    const quote = side === 'buy' ? contract.ask : contract.bid;
    setLegs(previous => [{ ...previous[0], type: contract.type, side, strike: String(contract.strike), premium: quote !== null && Number.isFinite(quote) && quote >= 0 ? String(quote) : '' }]);
    setSelectedLiveContract(`${contract.type}:${contract.strike}:${side}`);
    setSelectedChainRow(null);
    setTemplate(side === 'buy' ? contract.type : 'custom');
    setContractChosen(true);
    changed();
  }
  function changeExpiry(value: string) {
    setExpiry(value);
    setShowAllStrikes(false);
    if (showLiveRows) {
      setSelectedLiveContract('');
      setSelectedChainRow(null);
      setContractChosen(false);
    }
    changed();
  }
  function changeChainStrike(row: number, value: string) {
    setChainStrikes(previous => previous.map((strike, index) => index === row ? value : strike));
    if (selectedChainRow === row) {
      setLegs(previous => [{ ...previous[0], strike: value, premium: '' }]);
      changed();
    }
  }
  function removeChainStrike(row: number) {
    setChainStrikes(previous => previous.filter((_, index) => index !== row));
    if (selectedChainRow === row) {
      setSelectedChainRow(null);
      setContractChosen(false);
      changed();
    } else if (selectedChainRow !== null && selectedChainRow > row) setSelectedChainRow(selectedChainRow - 1);
  }
  function updateLeg(index: number, value: Partial<DraftLeg>) {
    if (mode === 'simple' && value.strike !== undefined && selectedChainRow !== null) {
      setChainStrikes(previous => previous.map((strike, row) => row === selectedChainRow ? value.strike! : strike));
    }
    if (mode === 'simple' && value.strike !== undefined) setSelectedLiveContract('');
    setLegs(previous => previous.map((leg, position) => position === index ? { ...leg, ...value } : leg));
    if (mode === 'custom' && (value.side || value.type || value.quantity)) setTemplate('custom');
    changed();
  }
  function calculate(event: React.FormEvent) {
    event.preventDefault();
    try {
      const number = (value: string) => value.trim() ? Number(value) : NaN;
      const strikes = legs.map(leg => number(leg.strike));
      const ascending = ['bull-call', 'bear-call'].includes(template);
      const descending = ['bear-put', 'bull-put'].includes(template);
      if ((ascending && !(strikes[0] < strikes[1])) || (descending && !(strikes[0] > strikes[1])) || (template === 'condor' && !strikes.every((strike, index) => index === 0 || strike > strikes[index - 1]))) {
        setError(ui('请核对策略的行权价顺序，或改用自定义组合。', 'Check the strike order, or use custom legs.'));
        setResult(null); return;
      }
      const next = evaluateOptionPayoff({ expiry, target: number(target), ...(spot.trim() ? { spot: number(spot) } : {}), feePerContract: number(fee), multiplier: future?.multiplier ?? 100,
        legs: legs.map(leg => ({ type: leg.type, side: leg.side, strike: number(leg.strike), premium: number(leg.premium), quantity: number(leg.quantity) })) });
      setResult(next); setError('');
    } catch { setResult(null); setError(ui('请核对到期日、价格与合约数量。', 'Check the expiry, prices and contract quantities.')); }
  }
  const breakevens = result ? [...result.breakevens.map(price), ...result.breakevenRanges.map(range => `${price(range.from)}–${range.to === null ? '∞' : price(range.to)}`)].join(' / ') || ui('无', 'None') : '';
  function liveQuoteCell(contract: IndicativeOptionContract | undefined, side: OptionLeg['side']) {
    if (!contract) return <td className="ow-chain-empty">{'—'}</td>;
    const quote = side === 'buy' ? contract.ask : contract.bid;
    const available = quote !== null && Number.isFinite(quote) && quote >= 0;
    const action = side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell');
    const label = `${action} ${contract.type === 'call' ? ui('看涨', 'Call') : ui('看跌', 'Put')}${ui('，', ', ')}${price(contract.strike)}`;
    return <td><button type="button" className={`ow-chain-quote ${side === 'sell' ? 'ow-bid' : 'ow-ask'}`} aria-label={label} aria-pressed={contractChosen && selectedLiveContract === `${contract.type}:${contract.strike}:${side}`} title={contract.quoteTime ? `${ui('报价时间', 'Quote time')} ${contract.quoteTime}` : ui('报价时间未知', 'Quote time unavailable')} onClick={() => chooseLiveContract(contract, side)}>{available ? price(quote as number) : '—'}</button></td>;
  }

  const spotRow = <tr className="ow-chain-spot-row"><td colSpan={5}><span>{ui('标的', 'Underlying')}</span><strong>{money(spotValue)}</strong></td></tr>;
  const quoteState = mode === 'simple' && chain && showLiveRows ? `${ui('参考报价', 'Indicative quotes')}${quoteAge(chain.fetchedAt) ? ` ${ui('获取于', 'fetched')} ${quoteAge(chain.fetchedAt)}` : ''}` : chainLoading ? ui('读取报价中', 'Loading quotes') : manualOnly ? ui('仅手动报价', 'Manual quotes only') : ui('手动报价', 'Manual quotes');
  // Portalled so the desk toolbar's pill styles and overflow never reach the dialog.
  return createPortal(<Dialog open onClose={onClose} title={ui('期权推演', 'Options scenarios')} size="lg" className="ow-dialog">
    <p className="ow-context">{symbol || ui('自定义', 'Custom')}<span className="ow-manual">{quoteState}</span></p>
    <div className="ow-mode"><Segmented label={ui('推演模式', 'Scenario mode')} items={[{ value: 'simple', label: ui('简单', 'Simple') }, { value: 'custom', label: ui('自定义', 'Custom') }]} value={mode} onChange={next => {
      if (next === 'simple') { setMode('simple'); setChainStrikes([legs[0].strike]); setSelectedChainRow(null); setSelectedLiveContract(''); setContractChosen(false); setLegs(previous => [previous[0]]); setTemplate(legs[0].side === 'buy' ? legs[0].type : 'custom'); }
      else setMode('custom');
      changed();
    }} /></div>
    <form className={`ow-body ow-mode-${mode}`} onSubmit={calculate}>
      {mode === 'simple' && <>
        <div className="ow-chain-expiry">
          <label htmlFor="ow-chain-expiry">{ui('到期日', 'Expiry')}{chain?.expirations.length ? <Select id="ow-chain-expiry" value={expiry} onValueChange={changeExpiry}>{chain.expirations.map(date => <SelectOption key={date} value={date}>{date}</SelectOption>)}{expiry && !chain.expirations.includes(expiry) && <SelectOption value={expiry}>{expiry}</SelectOption>}</Select> : expiryInput({ id: 'ow-chain-expiry', value: expiry, onChange: changeExpiry })}</label>
          {Number(spot) > 0 && <span className="ow-chain-spot">{ui('标的', 'Underlying')}<strong>{money(Number(spot))}</strong></span>}
        </div>
        {liveRows.length > 0 && <div className="ow-chain-tools">
          {showLiveRows && hasMoreStrikes && <Button type="button" variant="ghost" size="sm" aria-expanded={expanded} onClick={() => setShowAllStrikes(current => !current)}>{expanded ? ui('收起', 'Collapse') : <>{ui('全部行权价', 'All strikes')}{" "}<span>{liveRows.length}</span></>}</Button>}
          <Button type="button" variant="ghost" size="sm" className="ow-chain-source" onClick={() => { setManualChain(current => !current); setContractChosen(false); setSelectedChainRow(null); setSelectedLiveContract(''); changed(); }}>{manualChain ? ui('期权链', 'Option chain') : ui('手动输入行权价', 'Enter strike manually')}</Button>
        </div>}
        <div ref={scrollRef} className={showLiveRows ? `ow-chain-scroll is-live${expanded ? ' is-all' : ''}` : 'ow-chain-scroll'}><table className="ow-chain" aria-label={ui('期权链', 'Option chain')}>
          <thead>
            <tr><th colSpan={2} scope="colgroup">{ui('看涨', 'Calls')}</th><th rowSpan={2} scope="col">{ui('行权价', 'Strike')}</th><th colSpan={2} scope="colgroup">{ui('看跌', 'Puts')}</th></tr>
            <tr><th className="ow-bid" scope="col">{ui('买价', 'Bid')}</th><th className="ow-ask" scope="col">{ui('卖价', 'Ask')}</th><th className="ow-bid" scope="col">{ui('买价', 'Bid')}</th><th className="ow-ask" scope="col">{ui('卖价', 'Ask')}</th></tr>
          </thead>
          <tbody>{showLiveRows ? <>{visibleRows.map((row, index) => <Fragment key={row.strike}>
            {index === dividerIndex && spotRow}
            <tr>
              {liveQuoteCell(row.call, 'sell')}{liveQuoteCell(row.call, 'buy')}
              <td className="ow-chain-strike ow-chain-live-strike">{price(row.strike)}</td>
              {liveQuoteCell(row.put, 'sell')}{liveQuoteCell(row.put, 'buy')}
            </tr>
          </Fragment>)}{dividerIndex === visibleRows.length && spotRow}</> : chainStrikes.map((strike, row) => <tr key={row}>
            {(['sell', 'buy'] as const).map(side => <td key={side}><button type="button" className={`ow-chain-quote ${side === 'sell' ? 'ow-bid' : 'ow-ask'}`} aria-label={`${side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell')} ${ui('看涨', 'Call')}${strike ? `${ui('，', ', ')}${strike}` : ''}`} title={`${side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell')} ${ui('看涨', 'Call')}`} aria-pressed={contractChosen && selectedChainRow === row && legs[0].type === 'call' && legs[0].side === side} onClick={() => chooseContract('call', side, row)}><Plus size={14} aria-hidden="true" /></button></td>)}
            <td className="ow-chain-strike"><input type="number" min="0.0001" max="10000000" step="any" value={strike} aria-label={ui(`行权价 ${row + 1}`, `Strike ${row + 1}`)} onChange={event => changeChainStrike(row, event.target.value)} />{chainStrikes.length > 1 && <button className="ow-chain-remove" type="button" aria-label={ui(`删除行权价 ${row + 1}`, `Remove strike ${row + 1}`)} onClick={() => removeChainStrike(row)}><X size={12} aria-hidden="true" /></button>}</td>
            {(['sell', 'buy'] as const).map(side => <td key={side}><button type="button" className={`ow-chain-quote ${side === 'sell' ? 'ow-bid' : 'ow-ask'}`} aria-label={`${side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell')} ${ui('看跌', 'Put')}${strike ? `${ui('，', ', ')}${strike}` : ''}`} title={`${side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell')} ${ui('看跌', 'Put')}`} aria-pressed={contractChosen && selectedChainRow === row && legs[0].type === 'put' && legs[0].side === side} onClick={() => chooseContract('put', side, row)}><Plus size={14} aria-hidden="true" /></button></td>)}
          </tr>)}</tbody>
        </table></div>
        {showLiveRows && chain?.partial && <p className="ow-chain-meta">{ui('部分合约缺少数据', 'Some contracts have missing data')}</p>}
        {!showLiveRows && <Button type="button" variant="ghost" size="sm" className="ow-chain-add" disabled={chainStrikes.length >= 8} onClick={() => setChainStrikes(previous => [...previous, ''])}><Plus size={14} aria-hidden="true" />{ui('添加行权价', 'Add strike')}</Button>}
        {showLiveRows && gammaDisplay.some(level => level.call > 0 || level.put > 0) && <details className="ow-gamma">
          <summary className="ui-disclosure"><span>{ui('Gamma', 'Gamma')}</span><span>{ui('看涨 − 看跌', 'Call − Put')}</span><ChevronDown size={14} aria-hidden="true" /></summary>
          <div className="ow-gamma-content">
            <div id={`${gammaId}-unit`} className="ow-gamma-unit">{ui('标的每变动 1% 的名义 Gamma', 'Notional gamma per 1% underlying move')}</div>
            <div className="ow-gamma-bars" aria-describedby={`${gammaId}-unit`} role="img" aria-label={ui('各行权价看涨与看跌 Gamma 分布', 'Call and Put gamma by strike')}>
              {gammaDisplay.map(level => <div className="ow-gamma-row" key={level.strike}>
                <span className="ow-gamma-put-bar"><i style={{ width: `${level.put / gammaMax * 100}%` }} /></span>
                <strong>{price(level.strike)}</strong>
                <span className="ow-gamma-call-bar"><i style={{ width: `${level.call / gammaMax * 100}%` }} /></span>
              </div>)}
            </div>
            <dl className="ow-gamma-levels">
              {gammaPeakCall && gammaPeakCall.call > 0 && <div><dt>{ui('看涨峰值', 'Call peak')}</dt><dd><span>{ui("行权价", "Strike")} <b>{price(gammaPeakCall.strike)}</b></span><span>{ui("名义 Gamma", "Notional gamma")} <b>${compactAmount(gammaPeakCall.call)}</b></span></dd></div>}
              {gammaPeakPut && gammaPeakPut.put > 0 && <div><dt>{ui('看跌峰值', 'Put peak')}</dt><dd><span>{ui("行权价", "Strike")} <b>{price(gammaPeakPut.strike)}</b></span><span>{ui("名义 Gamma", "Notional gamma")} <b>${compactAmount(gammaPeakPut.put)}</b></span></dd></div>}
              {gammaPeakNet && Math.abs(gammaPeakNet.net) > 0 && <div><dt>{ui('净 Gamma 峰值', 'Net peak')}</dt><dd><span>{ui("行权价", "Strike")} <b>{price(gammaPeakNet.strike)}</b></span><span>{ui("名义 Gamma", "Notional gamma")} <b>${compactAmount(gammaPeakNet.net)}</b></span></dd></div>}
            </dl>
          </div>
        </details>}
        {contractChosen && <div className="ow-simple-contract">
          <div className="ow-selected-contract">{legs[0].type === 'call' ? ui('看涨', 'Call') : ui('看跌', 'Put')}<span>{legs[0].side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell')}</span></div>
          <div className="ow-simple-fields">
            <label>{ui('行权价', 'Strike')}<input type="number" min="0.0001" max="10000000" step="any" required value={legs[0].strike} placeholder="—" onChange={event => updateLeg(0, { strike: event.target.value })} /></label>
            <label>{premiumLabel}<input type="number" min="0" max="10000000" step="any" required value={legs[0].premium} placeholder="—" onChange={event => updateLeg(0, { premium: event.target.value })} /></label>
            <label>{ui('张数', 'Contracts')}<input type="number" min="1" max="10000" step="1" required value={legs[0].quantity} onChange={event => updateLeg(0, { quantity: event.target.value })} /></label>
          </div>
          <div className="ow-simple-target"><label>{ui('目标价', 'Target price')}<input type="number" min="0" max="10000000" step="any" required value={target} placeholder="—" onChange={event => { setTarget(event.target.value); changed(); }} /></label><Button type="submit" className="ow-calculate">{ui('查看损益', 'View payoff')}<ArrowRight size={16} /></Button></div>
          <details className="ow-optional"><summary>{ui('价格与费用', 'Price & fees')}</summary><div className="ow-simple-fields"><label>{ui('标的价格', 'Underlying price')}<input type="number" min="0.0001" max="10000000" step="any" value={spot} placeholder="—" onChange={event => { setSpot(event.target.value); changed(); }} /></label><label>{ui('费用 / 张', 'Fee / contract')}<input type="number" min="0" max="10000" step="any" required value={fee} onChange={event => { setFee(event.target.value); changed(); }} /></label></div></details>
        </div>}
      </>}
      {mode === 'custom' && <>
      <div className="ow-fields">
        <label>{ui('策略', 'Strategy')}<Select aria-label={ui('策略', 'Strategy')} value={template} onValueChange={selectedValue => { const value = selectedValue as Template; setTemplate(value); setLegs(templateLegs(value)); changed(); }}>{templates.map(item => <SelectOption key={item.id} value={item.id}>{item.label}</SelectOption>)}</Select></label>
        <label>{ui('到期日', 'Expiry')}{expiryInput({ value: expiry, onChange: value => { setExpiry(value); changed(); } })}</label>
        <label>{ui('标的价格', 'Underlying price')}<input type="number" min="0.0001" max="10000000" step="any" value={spot} placeholder="—" onChange={event => { setSpot(event.target.value); changed(); }} /></label>
        <label>{ui('目标价', 'Target price')}<input type="number" min="0" max="10000000" step="any" required value={target} placeholder="—" onChange={event => { setTarget(event.target.value); changed(); }} /></label>
      </div>
      <div className="ow-legs">
        {legs.map((leg, index) => <fieldset className="ow-leg" key={index}><legend>{ui('合约', 'Leg')} {index + 1}</legend>
          <label>{ui('方向', 'Side')}<Select aria-label={ui('方向', 'Side')} value={leg.side} onValueChange={selectedValue => updateLeg(index, { side: selectedValue as OptionLeg['side'] })}><SelectOption value="buy">{ui('买入', 'Buy')}</SelectOption><SelectOption value="sell">{ui('卖出', 'Sell')}</SelectOption></Select></label>
          <label>{ui('类型', 'Type')}<Select aria-label={ui('类型', 'Type')} value={leg.type} onValueChange={selectedValue => updateLeg(index, { type: selectedValue as OptionLeg['type'] })}><SelectOption value="call">{ui('看涨', 'Call')}</SelectOption><SelectOption value="put">{ui('看跌', 'Put')}</SelectOption></Select></label>
          <label>{ui('行权价', 'Strike')}<input type="number" min="0.0001" max="10000000" step="any" required value={leg.strike} placeholder="—" onChange={event => updateLeg(index, { strike: event.target.value })} /></label>
          <label>{premiumLabel}<input type="number" min="0" max="10000000" step="any" required value={leg.premium} placeholder="—" onChange={event => updateLeg(index, { premium: event.target.value })} /></label>
          <label>{ui('张数', 'Contracts')}<input type="number" min="1" max="10000" step="1" required value={leg.quantity} onChange={event => updateLeg(index, { quantity: event.target.value })} /></label>
          <Button type="button" variant="ghost" size="icon" className="ow-remove" disabled={legs.length === 1} aria-label={ui(`删除合约 ${index + 1}`, `Remove leg ${index + 1}`)} onClick={() => { setLegs(previous => previous.filter((_, position) => position !== index)); setTemplate('custom'); changed(); }}><Trash2 size={15} /></Button>
        </fieldset>)}
      </div>
      <div className="ow-form-actions"><Button type="button" variant="ghost" size="sm" disabled={legs.length >= 4} onClick={() => { setLegs(previous => [...previous, draftLeg()]); setTemplate('custom'); changed(); }}><Plus size={15} />{ui('添加合约', 'Add leg')}</Button><label className="ow-fee">{ui('费用 / 张', 'Fee / contract')}<input type="number" min="0" max="10000" step="any" required value={fee} onChange={event => { setFee(event.target.value); changed(); }} /></label><Button type="submit" className="ow-calculate">{ui('计算推演', 'Calculate')}<ArrowRight size={15} /></Button></div>
      </>}
      {error && <StateLine kind="error">{error}</StateLine>}
    </form>
    {result && <section className="ow-results" aria-label={ui('推演结果', 'Scenario results')} aria-live="polite">
      <div className="ow-result-top"><div><span>{ui('目标价损益', 'P&L at target')}</span><strong className={result.targetProfit >= 0 ? 'ow-positive' : 'ow-negative'}>{money(result.targetProfit)}</strong></div><Button type="button" variant="ghost" size="sm" disabled={comparisons.length >= 3} onClick={() => setComparisons(previous => [...previous, { name: mode === 'simple' ? `${legs[0].side === 'buy' ? ui('买入', 'Buy') : ui('卖出', 'Sell')} ${legs[0].type === 'call' ? 'Call' : 'Put'}` : templates.find(item => item.id === template)!.label, target: Number(target), expiry, result }])}>{ui('加入对比', 'Compare')}</Button></div>
      <PayoffChart result={result} target={Number(target)} />
      <dl className="ow-metrics"><div><dt>{ui('净成本', 'Net cost')}</dt><dd>{money(result.netCost)}</dd></div><div><dt>{ui('最大盈亏', 'Best P&L')}</dt><dd>{result.profitUnlimited ? ui('无上限', 'Unlimited') : money(result.maxProfit!)}</dd></div><div><dt>{ui('最大亏损', 'Max loss')}</dt><dd className={result.lossUnlimited ? 'ow-negative' : ''}>{result.lossUnlimited ? ui('无上限', 'Unlimited') : money(result.maxLoss!)}</dd></div><div><dt>{ui('盈亏平衡价', 'Breakeven')}</dt><dd>{breakevens}</dd></div></dl>
    </section>}
    {comparisons.length > 0 && <section className="ow-comparisons" aria-label={ui('情景对比', 'Scenario comparison')}><div className="ow-comparison-head"><h3>{ui('情景对比', 'Scenario comparison')}</h3><Button type="button" variant="ghost" size="sm" onClick={() => setComparisons([])}>{ui('清空', 'Clear')}</Button></div>{comparisons.map((item, index) => <div className="ow-comparison-row" key={index}><span>{item.name}<small><span>{item.expiry}</span>{" "}<span>{price(item.target)}</span></small></span><span className={item.result.targetProfit >= 0 ? 'ow-positive' : 'ow-negative'}>{money(item.result.targetProfit)}</span><span>{ui('最大亏损', 'Max loss')} {item.result.lossUnlimited ? ui('无上限', 'Unlimited') : money(item.result.maxLoss!)}</span></div>)}</section>}
    <footer className="ow-footer"><div className="ow-footer-units"><span>{ui('到期损益', 'At expiry')}</span>{" "}{standardMultiplier && <span>{ui('100 股 / 张', '100 shares / contract')}</span>}{" "}{future && <span>{ui(`合约乘数 ${formatUsd(future.multiplier)} / 点`, `Multiplier ${formatUsd(future.multiplier)} / point`)}</span>}</div></footer>
  </Dialog>, document.body);
}

export default OptionsWorkbench;
