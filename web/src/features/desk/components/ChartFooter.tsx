import type { Dispatch, SetStateAction } from "react";
import { Activity, ChevronDown, PanelBottom, Square } from "lucide-react";
import { BottomDock } from "../../../components/BottomDock";
import StateLine from "../../../components/ui/StateLine";
import { type Bar, isDailyPlus } from "../../../lib/helpers";
import type { SnapshotState } from "../hooks/useChartFeed";
import { ui } from "../../../i18n";
import type { ConnectionState } from "../hooks/useChartFeed";
import type { DockLog } from "../hooks/useDockLog";
import type { AiSignal } from "../aiSignalHistory";
import { LIVE_BACKOFF } from "../../../lib/api";
import { barPendingLabel, delayedBarsLabel, periods } from "../deskLabels";

// Feed errors and the reconnect state: a small glass notice under the headline, only while there is one.
export function ChartNotices({ shownError, pending, reconnect, reconnectFailed, resume, onStartLive }: {
  shownError: string;
  // Seconds until the scheduled history retry; 0 once a tile is only polled; null when no retry is scheduled.
  pending: number | null;
  reconnect: number;
  reconnectFailed: boolean;
  resume: boolean;
  onStartLive: () => void;
}) {
  const live = reconnect > 0
    ? <StateLine kind="loading">{ui(`重连中 (${reconnect}/${LIVE_BACKOFF.length})`, `Reconnecting (${reconnect}/${LIVE_BACKOFF.length})`)}</StateLine>
    : resume
      ? <StateLine kind="empty" action={{ label: ui("重新开启实时更新", "Turn live updates back on"), onClick: onStartLive }}>{ui("实时更新已暂停", "Live updates paused")}</StateLine>
      : reconnectFailed && <StateLine kind="empty" action={{ label: ui("重新连接", "Reconnect"), onClick: onStartLive }}>{ui("实时连接已断开", "Live connection lost")}</StateLine>;
  if (!shownError && !live) return null;
  return (
    <div className="studio-notices">
      {shownError && <StateLine kind={pending === null ? "error" : pending > 0 ? "loading" : "empty"}>{shownError}</StateLine>}
      {live}
    </div>
  );
}

// The source line over the bottom of the plot: what the bars are, their period and their time.
export function ChartSource({ bars, lastBar, connState, snapshotState, delayed, interval, sourceAsOf }: {
  bars: Bar[];
  lastBar: Bar | undefined;
  connState: ConnectionState;
  snapshotState: SnapshotState;
  delayed: boolean;
  interval: string;
  sourceAsOf: string | null;
}) {
  return (
    <div className="studio-chart-footer">
      <span>
        {snapshotState === "dailyPending"
          ? barPendingLabel(interval)
          : snapshotState === "cached" || snapshotState === "stale"
          ? snapshotState === "stale" ? ui("更新失败", "Update failed") : ui("非实时", "Not live")
          : connState === "live"
          ? ui("实时行情", "Live data")
          : delayed && isDailyPlus(interval)
            ? delayedBarsLabel(interval)
            : bars.length
              ? ui("历史行情", "Historical data")
              : ui("尚未加载", "Not loaded")}
      </span>{" "}
      <span>{periods().find((period) => period.id === interval)?.label ?? interval}</span>{" "}
      {lastBar && (
        <time
          className="studio-source-time"
          dateTime={sourceAsOf || new Date(lastBar.t * 1000).toISOString()}
        >
          {ui(
            sourceAsOf ? "行情时间" : "末根时间",
            sourceAsOf ? "As of" : "Last bar",
          )}{" "}
          {new Date(sourceAsOf || lastBar.t * 1000).toLocaleString(
            ui("zh-CN", "en-US"),
            {
              timeZone: "America/New_York",
              month: "2-digit",
              day: "2-digit",
              hour: "2-digit",
              minute: "2-digit",
              hour12: false,
            },
          )}{" "}
          ET
        </time>
      )}
    </div>
  );
}

// Live updates, the last group of the floating toolbar. Between 1180 and 1679px the label is read, not shown (chart-studio.css).
export function LiveButton({ signedOut, isLive, connState, onToggleLive }: {
  signedOut: boolean;
  isLive: boolean;
  connState: ConnectionState;
  onToggleLive: () => void;
}) {
  return (
    <div className="studio-live">
      {signedOut && <span id="studio-live-hint" className="ui-visually-hidden">{ui("登录后可使用", "Sign in to use")}</span>}
      <button
        className={`studio-live-button ${isLive ? "active" : ""}`}
        aria-pressed={isLive}
        title={signedOut ? ui("登录后可使用", "Sign in to use") : ui("实时更新", "Live updates")}
        aria-describedby={signedOut ? "studio-live-hint" : undefined}
        onClick={onToggleLive}
        disabled={!isLive && connState === "connecting"}
      >
        {isLive ? <Square size={11} /> : <Activity size={13} />}
        <span className="studio-live-label">{ui("实时更新", "Live updates")}</span>
      </button>
    </div>
  );
}

// 研究过程: the last section of the inspector, the dock's three tabs inside.
export function ResearchLog({ dockOpen, setDockOpen, docklogs, reasoning, signals }: {
  dockOpen: boolean;
  setDockOpen: Dispatch<SetStateAction<boolean>>;
  docklogs: DockLog[];
  reasoning: string;
  signals: AiSignal[];
}) {
  return (
    <div className="studio-log">
      <button
        type="button"
        className="studio-dock-toggle"
        onClick={() => setDockOpen((value) => !value)}
        aria-expanded={dockOpen}
      >
        <PanelBottom size={15} />
        {ui("研究过程", "Research log")}
        <ChevronDown size={14} className={dockOpen ? "is-open" : ""} />
      </button>
      {dockOpen && (
        <div className="studio-dock">
          <BottomDock
            logs={docklogs}
            reasoning={reasoning}
            signalHistory={signals}
          />
        </div>
      )}
    </div>
  );
}
