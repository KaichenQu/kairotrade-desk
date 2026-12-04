import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';

export interface ListRowProps {
  /** Logo or glyph. */
  leading?: ReactNode;
  title: ReactNode;
  /** Quiet second fact (name, exchange, author). */
  subtitle?: ReactNode;
  /** The figure that matters: heaviest in the row, tabular, right-aligned. */
  trailing?: ReactNode;
  /** The change beside (below 600: under) the figure. */
  meta?: ReactNode;
  /** The whole row becomes the link; `label` names it when the visible text is not enough. */
  href?: string;
  onClick?(): void;
  label?: string;
}

// One borderless row of a `.ui-list` (`<ul className="ui-list">`): 48 px (44 on touch), one hairline between rows. Below
// 600 it turns into two lines, title over subtitle and figure over change, and keeps every value.
export function ListRow({ leading, title, subtitle, trailing, meta, href, onClick, label }: ListRowProps) {
  const body = <>
    {leading && <span className="ui-list-leading">{leading}</span>}
    <span className="ui-list-text"><span className="ui-list-title">{title}</span>{subtitle && <span className="ui-list-subtitle">{subtitle}</span>}</span>
    {(trailing || meta) && <span className="ui-list-figures">{trailing && <span className="ui-list-trailing">{trailing}</span>}{meta && <span className="ui-list-meta">{meta}</span>}</span>}
  </>;
  return <li className="ui-list-row">
    {href ? <Link className="ui-list-body" to={href} aria-label={label}>{body}</Link>
      : onClick ? <button type="button" className="ui-list-body" onClick={onClick} aria-label={label}>{body}</button>
        : <div className="ui-list-body">{body}</div>}
  </li>;
}
export default ListRow;
