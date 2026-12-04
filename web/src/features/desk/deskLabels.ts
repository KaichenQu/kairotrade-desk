import { ui } from "../../i18n";
import type { ConnectionState } from "./hooks/useChartFeed";

export const periods = () => [
  { id: "5m", label: ui("5分钟", "5 min") },
  { id: "15m", label: ui("15分钟", "15 min") },
  { id: "1h", label: ui("1小时", "1 hour") },
  { id: "4h", label: ui("4小时", "4 hours") },
  { id: "1d", label: ui("日线", "Daily") },
  { id: "1w", label: ui("周线", "Weekly") },
];
// The daily-bar statuses name the period on screen, so a weekly chart never says 日线.
export const delayedBarsLabel = (interval: string) => interval === "1w" ? ui("延迟周线", "Delayed weekly") : ui("延迟日线", "Delayed daily");
export const barPendingLabel = (interval: string) => interval === "1w" ? ui("周线待更新", "Weekly bar not updated") : ui("日线待更新", "Daily bar not updated");
export const connectionLabel = (state: ConnectionState) => ({
  idle: ui("等待加载", "Waiting to load"),
  connecting: ui("加载中", "Loading"),
  loaded: ui("历史行情", "Historical data"),
  live: ui("实时更新", "Live"),
  error: ui("数据暂不可用", "Data unavailable"),
})[state];
