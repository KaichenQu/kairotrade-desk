import { Component, createRef, type ReactNode } from 'react';
import type { ScanCandidate } from '../../lib/scan';

const MOVE = { duration: 320, easing: 'cubic-bezier(.65, 0, .35, 1)' };
const ENTER = { duration: 320, easing: 'cubic-bezier(.22, 1, .36, 1)' };
const LEAVE = { duration: 120, easing: 'cubic-bezier(.55, 0, 1, .45)' };

type Props = { rows: ScanCandidate[]; compact: boolean; label: string; children: ReactNode };
type Paint = { node: HTMLElement; box: DOMRect; opacity: number; scale: number; border: string };
type RowPaint = { body: Paint; detail?: Paint };

function readRows(table: HTMLElement) {
  const origin = table.getBoundingClientRect();
  const paint = (node: HTMLElement): Paint => {
    const rect = node.getBoundingClientRect();
    const style = getComputedStyle(node);
    const scale = Number(style.scale) || 1;
    const box = new DOMRect(rect.left - origin.left, rect.top - origin.top, rect.width / scale, rect.height / scale);
    return { node, box, scale, opacity: Number(style.opacity), border: style.borderBottomWidth };
  };
  return new Map<string, RowPaint>([...table.querySelectorAll<HTMLElement>('.scan-row-body[data-ticker]')].map(node => {
    const detail = node.nextElementSibling as HTMLElement | null;
    return [node.dataset.ticker!, { body: paint(node), detail: detail && !detail.hidden ? paint(detail) : undefined }];
  }));
}

export default class ScanMotion extends Component<Props> {
  private table = createRef<HTMLDivElement>();
  private leaves = createRef<HTMLDivElement>();
  private media: MediaQueryList | null = null;
  private animations = new Map<HTMLElement, Animation>();
  private leaving = new Map<string, HTMLElement>();

  componentDidMount() {
    this.media = matchMedia('(prefers-reduced-motion: reduce)');
    this.media.addEventListener('change', this.onMotionChange);
  }

  componentWillUnmount() {
    this.media?.removeEventListener('change', this.onMotionChange);
    this.cancelMotion();
  }

  private onMotionChange = (event: MediaQueryListEvent) => { if (event.matches) this.cancelMotion(); };

  private cancelMotion() {
    for (const animation of this.animations.values()) animation.cancel();
    for (const node of this.leaving.values()) node.remove();
    this.animations.clear();
    this.leaving.clear();
  }

  // React owns the update. Measure its current paint immediately before the commit, including in-flight movement.
  getSnapshotBeforeUpdate(previous: Props) {
    const { compact, rows } = this.props;
    const table = this.table.current;
    if (!table?.animate || this.media?.matches) return null;
    if (previous.compact === compact && previous.rows.length === rows.length && previous.rows.every((row, index) =>
      row.ticker === rows[index].ticker && (compact || row.setup === rows[index].setup))) return null;
    return readRows(table);
  }

  componentDidUpdate(_previous: Props, _state: unknown, before: Map<string, RowPaint> | null) {
    const table = this.table.current;
    const leaves = this.leaves.current;
    if (!before || !table || !leaves) return;

    for (const [node, animation] of this.animations) {
      if (leaves.contains(node)) continue;
      animation.cancel();
      this.animations.delete(node);
    }

    const after = readRows(table);
    for (const [ticker, row] of after) {
      const exit = this.leaving.get(ticker);
      if (exit) {
        this.animations.get(exit)?.cancel();
        this.animations.delete(exit);
        this.leaving.delete(ticker);
        exit.remove();
      }
      const prior = before.get(ticker);
      if (!prior) {
        this.play(row.body.node, [{ opacity: 0, scale: .9 }, { opacity: 1, scale: 1 }], ENTER);
        continue;
      }
      this.move(prior.body, row.body);
      if (prior.detail && row.detail) this.move(prior.detail, row.detail);
    }

    for (const [ticker, row] of before) {
      if (after.has(ticker)) continue;
      const exit = document.createElement('div');
      exit.dataset.scanLeaving = ticker;
      exit.inert = true;
      exit.append(this.copy(row.body));
      if (row.detail) exit.append(this.copy(row.detail));
      leaves.append(exit);
      this.leaving.set(ticker, exit);
      this.play(exit, [{ opacity: 1 }, { opacity: 0 }], LEAVE, () => {
        this.leaving.delete(ticker);
        exit.remove();
      });
    }
  }

  private move(before: Paint, after: Paint) {
    const dx = before.box.x - after.box.x, dy = before.box.y - after.box.y;
    if (Math.abs(dx) + Math.abs(dy) < 1 && before.opacity === 1 && before.scale === 1) return;
    this.play(after.node, [
      { translate: `${dx}px ${dy}px`, opacity: before.opacity, scale: before.scale },
      { translate: '0 0', opacity: 1, scale: 1 },
    ], MOVE);
  }

  private copy({ node, box, opacity, scale, border }: Paint) {
    const copy = node.cloneNode(true) as HTMLElement;
    copy.removeAttribute('data-ticker');
    copy.removeAttribute('id');
    if (copy.classList.replace('scan-row-body', 'scan-row-copy')) copy.style.borderBottomWidth = border;
    copy.querySelectorAll('[id], [href], [aria-controls]').forEach(child => {
      child.removeAttribute('id');
      child.removeAttribute('href');
      child.removeAttribute('aria-controls');
    });
    Object.assign(copy.style, {
      left: `${box.x}px`, top: `${box.y}px`, width: `${box.width}px`, height: `${box.height}px`, opacity, scale,
    });
    return copy;
  }

  private play(node: HTMLElement, frames: Keyframe[], timing: KeyframeAnimationOptions, onFinish?: () => void) {
    const animation = node.animate(frames, timing);
    this.animations.set(node, animation);
    const finish = () => {
      if (this.animations.get(node) !== animation) return;
      this.animations.delete(node);
      onFinish?.();
    };
    void animation.finished.then(finish, finish);
  }

  render() {
    const { compact, label, children } = this.props;
    return <div ref={this.table} className={`scan${compact ? ' scan-compact' : ''}`} role="table" aria-label={label}>
      <div ref={this.leaves} className="scan-leaves" aria-hidden="true" />
      {children}
    </div>;
  }
}
