import { Section } from "./ui/Section";
import { Button } from "./ui/button";
import { StateLine } from "./ui/StateLine";
import { Link } from 'react-router-dom';
import { getLang, ui } from '../i18n';
import { useEffect, useRef, useState } from 'react';
import { CheckCheck, ArrowRight, ChevronDown } from 'lucide-react';
import type { Bar } from '../lib/helpers';
import { evaluatePriceAction } from '../lib/priceAction';
import type { PriceActionReport } from '../lib/priceAction';
import '../styles/price-action.css';

export default function PriceActionReview({
  bars,
  symbol,
  interval,
}: {
  bars: Bar[];
  symbol: string;
  interval: string;
}) {
  const [report, setReport] = useState<PriceActionReport | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const lang = getLang();
  const controller = useRef<AbortController | null>(null);
  useEffect(() => {
    controller.current?.abort();
    setReport(null);
    setError('');
    setLoading(false);
    return () => controller.current?.abort();
  }, [bars, symbol, interval, lang]);

  async function evaluate() {
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    setLoading(true);
    setError('');
    try {
      const next = await evaluatePriceAction(bars, symbol, interval, current.signal);
      if (!current.signal.aborted) setReport(next);
    } catch (failure) {
      if (!current.signal.aborted)
        setError(failure instanceof Error ? failure.message : ui('价格结构核对失败。', 'The price structure check failed.'));
    } finally {
      if (!current.signal.aborted) setLoading(false);
    }
  }

  return (
    <div className="pa-review">
      <Section variant="plain" actions={<Button variant="outline" size="sm" onClick={() => void evaluate()} aria-busy={loading} disabled={bars.length < 22}>{!loading && <CheckCheck size={14} aria-hidden="true" />}{loading ? ui('核对中', 'Checking') : ui('核对结构', 'Check structure')}</Button>}>
      {error && (
        <StateLine kind="error">{error}</StateLine>
      )}
      {!report && !loading && bars.length < 22 && (
        <StateLine kind="empty">{ui('数据不足，加载更多 K 线再核对', 'Insufficient data; load more bars to check')}</StateLine>
      )}
      {report && (
        <div className="pa-review-results" aria-live="polite">
          {!report.available ? (
            <StateLine kind="empty">{report.reason || ui('数据不足，加载更多 K 线再核对', 'Insufficient data; load more bars to check')}</StateLine>
          ) : (
            <>
              <div className="pa-summary">
                <span>{report.lastBarClosed ? ui('末根已收盘', 'Last bar closed') : ui('末根收盘未确认', 'Last close unconfirmed')}</span>
              </div>
              {report.referenceRange && (
                <dl className="pa-range">
                  <div>
                    <dt>{ui('参考上沿', 'Range high')}</dt>
                    <dd>
                      {report.referenceRange.high.toLocaleString(getLang() === 'en' ? 'en-US' : 'zh-CN', {
                        maximumFractionDigits: 4,
                      })}
                    </dd>
                  </div>
                  <div>
                    <dt>{ui('参考下沿', 'Range low')}</dt>
                    <dd>
                      {report.referenceRange.low.toLocaleString(getLang() === 'en' ? 'en-US' : 'zh-CN', {
                        maximumFractionDigits: 4,
                      })}
                    </dd>
                  </div>
                </dl>
              )}
              <div className="pa-observations">
                {report.observations.map((item) => (
                  <details key={item.id}>
                    <summary className="ui-disclosure">{item.title}<ChevronDown size={14} aria-hidden="true" /></summary>
                    <p>{item.interpretation}</p>
                    {item.invalidation && <p className="pa-invalidation">
                      <span>{ui('失效条件', 'Invalidation')}</span>
                      {item.invalidation}
                    </p>}
                    <Link to={`/methods/price-action#case-${item.source.caseNumber}`}>
                      {ui('判断依据', 'Method')}
                      <ArrowRight size={11} />
                    </Link>
                  </details>
                ))}
              </div>
            </>
          )}
        </div>
      )}
      </Section>
    </div>
  );
}
