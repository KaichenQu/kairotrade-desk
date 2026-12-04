import '../styles/sparkline.css';
import type { SparkPoint } from '../lib/api';
import { SPARK_WIDTH, SPARK_HEIGHT, sparkPoints, sparkBaselineY, validBaseline } from '../lib/sparkline';

export default function Sparkline({ points, slotCount, changePct, baseline, width = SPARK_WIDTH, height = SPARK_HEIGHT, className = '' }: {
  points: SparkPoint[];
  slotCount?: number;
  changePct?: number | null;
  baseline?: number | null;
  width?: number;
  height?: number;
  className?: string;
}) {
  if (points.length < 2) return null;
  const direction = changePct == null || !Number.isFinite(changePct)
    ? 'is-missing'
    : changePct > 0 ? 'is-up' : changePct < 0 ? 'is-down' : 'is-flat';
  return <svg className={`market-sparkline ${direction} ${className}`} width={width} height={height} viewBox={`0 0 ${width} ${height}`}
    aria-hidden="true">
    {validBaseline(baseline) && <line className="market-sparkline-baseline" x1="0" x2={width} y1={sparkBaselineY(points, baseline, height)} y2={sparkBaselineY(points, baseline, height)}
      strokeWidth="1" strokeDasharray="2 2" vectorEffect="non-scaling-stroke" />}
    <polyline points={sparkPoints(points, slotCount, width, height, baseline)} fill="none" stroke="currentColor" strokeWidth="1.25"
      strokeLinecap="round" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
  </svg>;
}
