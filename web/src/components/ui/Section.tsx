import { useId, type ReactNode } from 'react';

// A section's heading row: the title (17/600 in a region) and an optional action at the row's right end.
export function SectionHeading({ title, id, action }: { title: string; id?: string; action?: ReactNode }) {
  return <header className="ui-section-header ui-section-heading"><h2 id={id}>{title}</h2>{action && <div className="ui-section-actions">{action}</div>}</header>;
}

// `card` and `plain` serve the pages not yet redesigned; redesigned pages use `region` (no fill, separated by space, a hairline when `divided`).
export function Section({ title, titleId, actions, variant = 'card', divided, as: Tag = 'section', children }: { title?: string; titleId?: string; actions?: ReactNode; variant?: 'card' | 'plain' | 'region'; divided?: boolean; as?: 'section' | 'div'; children: ReactNode }) {
  const id = useId();
  return <Tag className={`ui-section ui-section-${variant}`} data-divided={divided || undefined} aria-labelledby={title ? titleId || id : undefined}>
    {(title || actions) && <header className="ui-section-header">{title && <h2 id={titleId || id}>{title}</h2>}{actions && <div className="ui-section-actions">{actions}</div>}</header>}
    {children}
  </Tag>;
}
export default Section;
