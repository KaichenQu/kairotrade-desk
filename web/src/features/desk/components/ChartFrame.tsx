import { useEffect, useRef, useState, type RefObject } from "react";
import { Crosshair, Expand, MessageSquareText, Minus, Plus, ScanSearch } from "lucide-react";
import { Button } from "../../../components/ui/button";
import StateLine from "../../../components/ui/StateLine";
import Chart, { type ChartHandle } from "../../../components/Chart";
import type { readIndicators } from "../../../lib/indicators";
import { type Bar, isDailyPlus } from "../../../lib/helpers";
import { ui } from "../../../i18n";
import { requireAccount } from "../../../lib/accountAccess";
import type { ConnectionState } from "../hooks/useChartFeed";
import ConfirmDialog from "../../../components/ConfirmDialog";
import DrawingToolbar from "./DrawingToolbar";
import ChartMenu, { type MenuItem } from "./ChartMenu";
import { useDrawings } from "../drawings/store";
import { newId, type Drawing, type Tool } from "../drawings/model";
import type { MenuRequest } from "../drawings/useDrawingLayer";
import { INTERVAL_SECONDS } from "../../../lib/priceAction";
import { useStructures } from "../structures/useStructures";

interface Props {
  chartRef: RefObject<ChartHandle>;
  bars: Bar[];
  symbol: string;
  // `<exchange>:<symbol>`: drawings belong to the instrument, not to its period.
  instrument: string;
  seriesKey: string;
  viewReset: number;
  theme: React.ComponentProps<typeof Chart>["theme"];
  interval: string;
  chartType: "candles" | "line";
  indicators: ReturnType<typeof readIndicators>;
  drawnSessionLevels: React.ComponentProps<typeof Chart>["sessionLevels"];
  showVolume: boolean;
  setHoveredBar: (bar: Bar | null) => void;
  connState: ConnectionState;
  signInRequired: boolean;
  // The notice under the headline shows the feed's own loading line, so the chart adds none of its own.
  pendingShown: boolean;
  onPriceScaleWidth: (width: number) => void;
  onReload: () => void;
  onAsk: () => void;
  // 形态 is on: the server's structures for this chart are drawn (useStructures).
  patterns: boolean;
  // 空头: short plans are shown too.
  shortOn: boolean;
  onScreenshot: () => void;
}

export default function ChartFrame({
  chartRef, bars, symbol, instrument, seriesKey, viewReset, theme, interval, chartType, indicators, drawnSessionLevels, showVolume,
  setHoveredBar, connState, signInRequired, pendingShown, onPriceScaleWidth, onReload, onAsk, patterns, shortOn, onScreenshot,
}: Props) {
  const shown = useStructures({ patterns, instrument, interval, bars, shortOn });
  const [crossOn, setCrossOn] = useState(true);
  const [drawings, setDrawings] = useDrawings(instrument);
  const [tool, setTool] = useState<Tool | null>(null);
  const [magnet, setMagnet] = useState(false);
  const [selected, setSelected] = useState<string | null>(null);
  // In memory only: hiding is for this look at this instrument.
  const [hidden, setHidden] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [menu, setMenu] = useState<MenuRequest | null>(null);
  useEffect(() => { setTool(null); setSelected(null); setHidden(false); setMenu(null); }, [instrument]);
  const remove = (id: string | null) => { setDrawings(drawings.filter(item => item.id !== id)); setSelected(null); };
  const deleteSelected = () => remove(selected);
  const add = (drawing: Drawing) => { setDrawings([...drawings, drawing]); setSelected(drawing.id); };
  const closeMenu = () => {
    if (document.activeElement?.closest(".studio-menu")) chartRef.current?.focus();
    setMenu(null);
  };
  // shortcut: a refused clipboard write shows nothing; add a notice if a browser without clipboard access matters.
  const copy = (text: string) => { void navigator.clipboard.writeText(text).catch(() => undefined); };
  const menuItems = (request: MenuRequest): MenuItem[] => {
    const { id, price } = request;
    if (id) {
      // The id comes from a hit on the drawings of this render.
      const original = drawings.find(item => item.id === id)!;
      return [
        ...(price ? [{ label: ui(`复制价格 ${price.text}`, `Copy price ${price.text}`), run: () => copy(price.text) }] : []),
        { label: ui("复制一份", "Duplicate"), run: () => add({ ...original, id: newId(), points: original.points.map(point => ({ ...point })) }) },
        { label: ui("删除", "Delete"), run: () => remove(id) },
      ];
    }
    return [
      ...(price ? [
        { label: ui(`在 ${price.text} 画水平线`, `Horizontal line at ${price.text}`), disabled: hidden, run: () => add({ id: newId(), tool: "hline", points: [price.point] }) },
        { label: ui(`复制价格 ${price.text}`, `Copy price ${price.text}`), run: () => copy(price.text) },
      ] : []),
      { label: hidden ? ui("显示画线", "Show drawings") : ui("隐藏画线", "Hide drawings"), run: () => { setHidden(!hidden); setTool(null); setSelected(null); } },
      { label: ui("清除全部画线", "Clear all drawings"), disabled: !drawings.length || hidden, run: () => setConfirming(true) },
      { label: ui("重置视图", "Reset view"), run: () => chartRef.current?.fitContent() },
      { label: ui("就此图提问", "Ask about this chart"), run: onAsk },
      { label: ui("截图分析", "Screenshot analysis"), run: onScreenshot },
    ];
  };
  return (
    <div className="studio-chart-frame">
      <div className="studio-chart-canvas">
        <Chart
          ref={chartRef}
          bars={bars}
          seriesKey={seriesKey}
          viewReset={viewReset}
          theme={theme}
          isDaily={isDailyPlus(interval)}
          chartType={chartType}
          indicators={indicators}
          sessionLevels={drawnSessionLevels}
          showVolume={showVolume}
          drawing={{
            drawings, hidden, tool, magnet, selected, barSeconds: INTERVAL_SECONDS[interval] ?? 86400,
            onChange: setDrawings, onAdd: add, onSelect: setSelected, onDelete: deleteSelected, onToolDone: () => setTool(null), onMenu: setMenu,
          }}
          patterns={shown}
          onHover={setHoveredBar}
          onPriceScaleWidth={onPriceScaleWidth}
        />
        {!bars.length && (connState === "connecting" || signInRequired || !pendingShown) && (
          <div className="studio-empty">
            {connState === "connecting"
              ? <StateLine kind="loading">{ui("正在加载行情", "Loading market data")}</StateLine>
              : signInRequired
              ? <StateLine kind="empty" action={{ label: ui("登录后查看", "Sign in to view"), onClick: () => requireAccount() }}>{""}</StateLine>
              : <StateLine kind="empty" action={{ label: ui("重新加载", "Reload"), onClick: onReload }}>{ui("暂无 K 线", "No bars yet")}</StateLine>}
          </div>
        )}
        <DrawingToolbar
          disabled={!bars.length || hidden} tool={tool} onTool={next => { setTool(next); setSelected(null); }}
          magnet={magnet} onMagnet={setMagnet}
          canDelete={!!selected} onDelete={deleteSelected}
          count={drawings.length} onClear={() => setConfirming(true)}
        />
        {menu && (
          <ChartMenu
            key={`${menu.x},${menu.y}`} x={menu.x} y={menu.y} items={menuItems(menu)} onClose={closeMenu}
            label={menu.id ? ui("画线操作", "Drawing actions") : ui("图表操作", "Chart actions")}
          />
        )}
        {confirming && (
          <ConfirmDialog
            title={ui(`清除 ${symbol} 的全部画线？`, `Clear all drawings on ${symbol}?`)}
            confirmLabel={ui("清除", "Clear")}
            onCancel={() => setConfirming(false)}
            onConfirm={() => { setConfirming(false); setDrawings([]); setSelected(null); }}
          />
        )}
      </div>
      <div className="studio-zoom" role="group" aria-label={ui("图表视图", "Chart view")}>
        <Button
          variant="ghost"
          size="icon"
          className="studio-icon"
          disabled={!bars.length}
          aria-label={ui("缩小", "Zoom out")}
          title={ui("缩小", "Zoom out")}
          onClick={() => chartRef.current?.zoomOut()}
        >
          <Minus size={16} />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className="studio-icon"
          disabled={!bars.length}
          aria-label={ui("放大", "Zoom in")}
          title={ui("放大", "Zoom in")}
          onClick={() => chartRef.current?.zoomIn()}
        >
          <Plus size={16} />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className="studio-icon"
          disabled={!bars.length}
          aria-label={ui("重置视图", "Reset view")}
          title={ui("重置视图", "Reset view")}
          onClick={() => chartRef.current?.fitContent()}
        >
          <Expand size={15} />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className="studio-icon"
          disabled={!bars.length}
          aria-label={ui("切换十字线", "Toggle crosshair")}
          aria-pressed={crossOn}
          title={ui("切换十字线", "Toggle crosshair")}
          onClick={() => { if (chartRef.current) setCrossOn(chartRef.current.toggleCross()); }}
        >
          <Crosshair size={15} />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className="studio-icon"
          disabled={!bars.length}
          aria-label={ui("就此图提问", "Ask about this chart")}
          title={ui("就此图提问", "Ask about this chart")}
          onClick={onAsk}
        >
          <MessageSquareText size={15} />
        </Button>
        {/* The right-click menu is mouse-only and iOS fires no contextmenu on a long press, so touch and keyboard enter 截图分析 here. */}
        <Button
          variant="ghost"
          size="icon"
          className="studio-icon"
          aria-label={ui("截图分析", "Screenshot analysis")}
          title={ui("截图分析", "Screenshot analysis")}
          onClick={onScreenshot}
        >
          <ScanSearch size={15} />
        </Button>
      </div>
    </div>
  );
}
