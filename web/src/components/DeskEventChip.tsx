import { useCallback, useEffect, useState } from "react";
import { getLang, ui } from "../i18n";
import { countdownParts, fetchCalendar, nextEvent, type CalendarResponse } from "../lib/marketEvents";
import { useVisibleInterval } from "../lib/useVisibleInterval";

const REFRESH_MS = 5 * 60 * 1000;
const TICK_MS = 30 * 1000;
const BAND_MS = 30 * 60 * 1000;

// Loaded once by LivePane and handed to the chip and the band; a failed refresh keeps the last good calendar, marked stale.
export function useCalendar(): CalendarResponse | null {
  const [calendar, setCalendar] = useState<CalendarResponse | null>(null);
  const load = useCallback(() => {
    const keepStale = () => setCalendar((previous) => previous && { ...previous, stale: true });
    fetchCalendar().then((next) => (next ? setCalendar(next) : keepStale()), keepStale);
  }, []);
  useEffect(load, [load]);
  useVisibleInterval(load, REFRESH_MS);
  return calendar;
}

// Own state, so the 30 s tick re-renders the chip and not the whole pane.
function useUpcoming(calendar: CalendarResponse | null) {
  const [now, setNow] = useState(() => Date.now());
  useVisibleInterval(() => setNow(Date.now()), TICK_MS);
  useEffect(() => setNow(Date.now()), [calendar]);
  const event = calendar ? nextEvent(calendar.events, now) : null;
  return event ? { event, remaining: event.time - now } : null;
}

function countdownText(ms: number) {
  const { days, hours, minutes } = countdownParts(ms);
  if (days > 0) return ui(`${days}天${hours}小时`, `${days}d ${hours}h`);
  if (hours > 0) return ui(`${hours}小时${minutes}分`, `${hours}h ${minutes}m`);
  return ui(`${minutes}分`, `${minutes}m`);
}

const eventName = (event: { name: string; nameEn: string }) => (getLang() === "en" ? event.nameEn : event.name);

export function DeskEventChip({ calendar }: { calendar: CalendarResponse | null }) {
  const upcoming = useUpcoming(calendar);
  if (!upcoming || !calendar) return null;
  const { event, remaining } = upcoming;
  const className = `desk-event-chip${calendar.stale ? " is-stale" : ""}`;
  return (
    <span className={className}>
      <span>{ui("下一事件", "Next event")}</span>{" "}
      <span>{eventName(event)}</span>{" "}
      <span>{countdownText(remaining)}</span>
      {event.unofficial && <small>{" "}{ui("非官方", "Unofficial")}</small>}
      {calendar.stale && <small>{ui("数据过期", "Data stale")}</small>}
    </span>
  );
}

export function DeskEventBand({ calendar }: { calendar: CalendarResponse | null }) {
  const upcoming = useUpcoming(calendar);
  if (!upcoming || upcoming.remaining > BAND_MS) return null;
  return (
    <div className="desk-event-band" role="status">
      <b>{eventName(upcoming.event)}</b>
      <span>{countdownText(upcoming.remaining)}</span>
    </div>
  );
}
