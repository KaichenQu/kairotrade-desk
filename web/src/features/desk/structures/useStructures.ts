import { useEffect, useMemo, useRef, useState } from "react";
import { isDailyPlus, type Bar } from "../../../lib/helpers";
import { fetchStructures, newestClosed, structureRetrySeconds, type StructuresReport } from "../../../lib/priceAction";

export interface Patterns { report: StructuresReport | null; failed: boolean }

// setTimeout holds at most 2^31 - 1 ms (about 24.8 days); a monthly recheck further out wakes early and waits again.
const LONGEST_WAIT = 2 ** 31 - 1;
const visibleNow = () => document.visibilityState !== "hidden";

// The server's structures for the chart while 形态 is on: one request when the overlay opens, one per newly closed bar
// the answer does not hold yet, one at the answer's recheckAt, and while the answer is behind, failed or empty a retry
// every bar length (structureRetrySeconds) on a timer new bars do not reset. A hidden tab asks nothing; on becoming
// visible it asks at once for what it missed. 空头 off hides short plans here, so flipping it sends no request.
export function useStructures({ patterns, instrument, interval, bars, shortOn }: {
  patterns: boolean; instrument: string; interval: string; bars: Bar[]; shortOn: boolean;
}): Patterns | undefined {
  const key = `${instrument}|${interval}`;
  const [answer, setAnswer] = useState<Patterns & { key: string } | null>(null);
  const [ask, setAsk] = useState(0);
  const [visible, setVisible] = useState(visibleNow);
  const [wake, setWake] = useState(0);
  // The newest closed bar and the time of the last request that went out.
  const asked = useRef<{ closedAt: number | null; at: number }>({ closedAt: null, at: 0 });
  // An ask waiting for its render: asked.current moves only when the request effect runs, and a recheck timer or
  // retry tick firing before that would read the old time and ask a second time (two requests on return to the tab).
  const queued = useRef(false);
  const request = () => {
    if (queued.current) return;
    queued.current = true;
    setAsk(count => count + 1);
  };
  const loaded = patterns && bars.length > 0;
  const closedAt = newestClosed(bars, interval);
  const retry = structureRetrySeconds(interval) * 1000;
  useEffect(() => {
    const changed = () => setVisible(visibleNow());
    document.addEventListener("visibilitychange", changed);
    return () => document.removeEventListener("visibilitychange", changed);
  }, []);
  // Declared before the timers below, so they see this request's time when it goes out in the same commit.
  useEffect(() => {
    queued.current = false;
    if (!loaded || !visibleNow()) return;
    asked.current = { closedAt, at: Date.now() };
    const controller = new AbortController();
    const [exchange, symbol] = instrument.split(":");
    fetchStructures(symbol, exchange, interval, controller.signal)
      .then(report => setAnswer({ key, report, failed: false }))
      .catch(() => { if (!controller.signal.aborted) setAnswer({ key, report: null, failed: true }); });
    return () => controller.abort();
  }, [loaded, key, ask]);
  // An answer for another instrument or period is never shown, not even for the frame before a new one arrives.
  const current = patterns && answer?.key === key ? answer : null;
  const asOf = current?.report?.asOf ?? null;
  // An intraday bar ends with its span, which the chart sees itself (behind); after the close the server's recheckAt
  // is only the next span's end, so taking it there would retry through the night.
  const recheckAt = isDailyPlus(interval) ? current?.report?.recheckAt ?? null : null;
  const behind = asOf !== null && closedAt !== null && closedAt > asOf;
  const due = loaded && (!current?.report || asOf === null || behind || recheckAt !== null && Date.now() >= recheckAt * 1000);
  useEffect(() => {
    if (!visible || !behind || asked.current.closedAt === closedAt) return;
    request();
  }, [visible, behind, closedAt]);
  // Before recheckAt no newer closed bar can exist, so the answer cannot change; at it, ask once unless a request
  // already went out after it.
  useEffect(() => {
    if (!visible || !loaded || recheckAt === null || asked.current.at >= recheckAt * 1000) return;
    const timer = window.setTimeout(() => {
      if (asked.current.at >= recheckAt * 1000) return;
      if (Date.now() >= recheckAt * 1000) request();
      else setWake(count => count + 1);
    }, Math.min(LONGEST_WAIT, Math.max(0, recheckAt * 1000 - Date.now())));
    return () => window.clearTimeout(timer);
  }, [visible, loaded, recheckAt, wake]);
  useEffect(() => {
    if (!visible || !due) return;
    // A tab that was hidden past a retry asks at once.
    if (Date.now() - asked.current.at >= retry) request();
    const timer = window.setInterval(request, retry);
    return () => window.clearInterval(timer);
  }, [visible, due, key]);
  // One object per answer and 空头 setting: the layer redraws when the report changes, and a crosshair move re-renders this.
  const report = current?.report ?? null;
  const shown = useMemo(() => report && !shortOn ? { ...report, plans: report.plans.filter(plan => plan.side === "long") } : report, [report, shortOn]);
  if (!patterns) return undefined;
  if (!shown) return { report: null, failed: current?.failed ?? false };
  return { report: shown, failed: false };
}
