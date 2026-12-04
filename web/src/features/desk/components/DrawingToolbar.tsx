import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { BrushCleaning, Magnet, MousePointer2, MoveUpRight, PenLine, RectangleHorizontal, Slash, Trash2 } from "lucide-react";
import { Button } from "../../../components/ui/button";
import StateLine from "../../../components/ui/StateLine";
import { ui } from "../../../i18n";
import { PHONE_DESK, useMediaQuery } from "../../../lib/useMediaQuery";
import type { Tool } from "../drawings/model";
import { useDrawingSaveFailed } from "../drawings/store";

const glyph = (children: ReactNode) => (
  <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" aria-hidden="true">{children}</svg>
);
const TOOLS: Array<{ tool: Tool | null; label: () => string; icon: ReactNode }> = [
  { tool: null, label: () => ui("选择", "Select"), icon: <MousePointer2 size={15} /> },
  { tool: "trend", label: () => ui("趋势线", "Trend line"), icon: <Slash size={15} /> },
  { tool: "ray", label: () => ui("射线", "Ray"), icon: <MoveUpRight size={15} /> },
  { tool: "hline", label: () => ui("水平线", "Horizontal line"), icon: glyph(<><path d="M2 8h12" /><circle cx="8" cy="8" r="1.5" fill="currentColor" /></>) },
  { tool: "channel", label: () => ui("平行通道", "Parallel channel"), icon: glyph(<path d="M2 9.5 11 3M5 13l9-6.5" />) },
  { tool: "rect", label: () => ui("矩形", "Rectangle"), icon: <RectangleHorizontal size={15} /> },
  { tool: "fib", label: () => ui("斐波那契回撤", "Fibonacci retracement"), icon: glyph(<path d="M2 3h12M2 6.5h8M2 9.5h10M2 13h12" />) },
];

interface Props {
  disabled: boolean;
  tool: Tool | null;
  onTool: (tool: Tool | null) => void;
  magnet: boolean;
  onMagnet: (on: boolean) => void;
  canDelete: boolean;
  onDelete: () => void;
  count: number;
  // Asks first: the confirmation lives in ChartFrame, shared with the chart's right-click menu.
  onClear: () => void;
}

// A vertical strip on the plot's left edge; under the desk's phone rules (PHONE_DESK), or when the pane is too short for it, it folds into one 画线 button.
export default function DrawingToolbar({ disabled, tool, onTool, magnet, onMagnet, canDelete, onDelete, count, onClear }: Props) {
  const narrow = useMediaQuery(PHONE_DESK);
  const [cramped, setCramped] = useState(false);
  const folded = narrow || cramped;
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  // The strip folds when its tools overflow it, and tries again once the pane is taller than when it folded; both run
  // before paint, so a strip that still does not fit never shows.
  const crampedAt = useRef(0);
  useLayoutEffect(() => {
    const strip = root.current, pane = strip?.parentElement;
    if (narrow || !strip || !pane) return;
    const check = () => {
      const tools = strip.querySelector<HTMLElement>(".studio-draw-tools");
      if (!cramped && tools && tools.scrollHeight > tools.clientHeight + 1) {
        crampedAt.current = pane.clientHeight;
        setCramped(true);
      } else if (cramped && pane.clientHeight > crampedAt.current) setCramped(false);
    };
    check();
    const observer = new ResizeObserver(check);
    observer.observe(pane);
    return () => observer.disconnect();
  }, [narrow, cramped]);
  const saveFailed = useDrawingSaveFailed();
  // Folded, the strip closes once the picked tool has placed its drawing (or Esc cancelled it).
  const previous = useRef(tool);
  useEffect(() => {
    if (previous.current && !tool) setOpen(false);
    previous.current = tool;
  }, [tool]);
  const button = (label: string, icon: ReactNode, onClick: () => void, extra: { pressed?: boolean; disabled?: boolean } = {}) => (
    <Button
      key={label}
      variant="ghost"
      size="icon"
      className="studio-icon"
      disabled={disabled || extra.disabled}
      aria-label={label}
      title={label}
      aria-pressed={extra.pressed}
      onClick={onClick}
    >
      {icon}
    </Button>
  );
  return (
    <div ref={root} className="studio-draw" data-folded={folded || undefined}>
      {folded && (
        <Button variant="ghost" size="icon" className="studio-icon studio-draw-toggle" disabled={disabled}
          aria-label={ui("画线", "Draw")} title={ui("画线", "Draw")} aria-expanded={open} onClick={() => setOpen(value => !value)}>
          <PenLine size={15} />
        </Button>
      )}
      {(!folded || open) && (
        <div className="studio-draw-tools" role="group" aria-label={ui("画线工具", "Drawing tools")}>
          {TOOLS.map(item => button(item.label(), item.icon, () => onTool(item.tool), { pressed: tool === item.tool }))}
          <span className="studio-draw-divider" aria-hidden="true" />
          {button(ui("吸附", "Magnet"), <Magnet size={15} />, () => onMagnet(!magnet), { pressed: magnet })}
          {button(ui("删除", "Delete"), <Trash2 size={15} />, onDelete, { disabled: !canDelete })}
          {button(ui("清除全部", "Clear all"), <BrushCleaning size={15} />, onClear, { disabled: !count })}
        </div>
      )}
      {saveFailed && <div className="studio-draw-error"><StateLine kind="error">{ui("画线未保存，浏览器存储已满或已停用", "Drawing not saved: browser storage is full or turned off")}</StateLine></div>}
    </div>
  );
}
