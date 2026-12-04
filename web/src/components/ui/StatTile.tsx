import type { ReactElement, ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Skeleton } from './Skeleton';

export interface StatTileProps {
  label: string;
  /** Formatted figure; pass `—` when the data has none (never a made-up value). */
  value: string | ReactElement;
  change?: string;
  changePct?: string;
  direction?: 'up' | 'down' | 'flat';
  /** A real sparkline (for example `<Sparkline …/>`), only when the data has one. */
  spark?: ReactNode;
  status?: ReactNode;
  /** Makes the whole tile a link. */
  href?: string;
  /** Skeleton in the figure's place; no number is shown. */
  loading?: boolean;
  motion?: boolean;
  sharedSymbol?: string;
}

// A large tabular figure over a small label, the change under it, and the sparkline when there is one.
export function StatTile({ label, value, change, changePct, direction, spark, status, href, loading, motion, sharedSymbol }: StatTileProps) {
  const body = <>
    {motion && <span className="ui-card-decoration ui-stat-backdrop" aria-hidden="true">
      <span className="ui-card-backplate" data-mk="tilt" data-mk-max="5" data-mk-backplate="" />
    </span>}
    <span className="ui-stat-label">{label}</span>
    {loading ? <Skeleton width="60%" height="var(--space-8)" /> : <span className="ui-stat-value">{value}</span>}
    {!loading && (change || changePct) && <span className="ui-stat-change" data-direction={direction}>{change}{change && changePct && ' '}{changePct}</span>}
    {!loading && spark && <span className="ui-stat-spark" aria-hidden="true">{spark}</span>}
    {!loading && status}
  </>;
  return href ? <Link className="ui-stat" data-depth-symbol={sharedSymbol} data-mk-spot={motion ? '' : undefined} to={href} aria-busy={loading || undefined}>{body}</Link> : <div className="ui-stat" aria-busy={loading || undefined}>{body}</div>;
}

// The tiles' grid: 2 × 2 below 600, three across to 1023, one row from 1024; hairlines between tiles, no fill.
export function StatTiles({ label, children }: { label?: string; children: ReactNode }) {
  return <div className="ui-stats" role={label ? 'group' : undefined} aria-label={label}>{children}</div>;
}
export default StatTile;
