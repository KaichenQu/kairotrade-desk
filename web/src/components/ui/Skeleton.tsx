import type { CSSProperties } from 'react';

// A placeholder block shaped like the content that is loading. It never shows a figure; the region around it sets aria-busy.
export function Skeleton({ width, height, radius }: { width?: string; height?: string; radius?: string }) {
  return <span className="ui-skeleton" aria-hidden="true" style={{ '--skeleton-w': width, '--skeleton-h': height, '--skeleton-r': radius } as CSSProperties} />;
}
export default Skeleton;
