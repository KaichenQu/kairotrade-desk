import { useEffect, useRef, useState } from "react";
import { getLang, ui } from "../i18n";
import {
  consensusRows,
  fetchAgentWatchIndex,
  fetchAgentWatchSource,
  localizeHeader,
  oddsGroup,
  ODDS_SOURCES,
  type AgentRecord,
  type AgentSourceCard,
  type AgentSourceDetail,
  type OddsGroup,
} from "../lib/agentWatch";
import { useResearchInterests } from "../lib/researchInterests";
import { StateLine } from "./ui/StateLine";
import { OverlayPresence } from "./ui/OverlayPresence";
import { toast } from "./ui/Motion";
import { OddsStrip } from "../features/agentwatch/OddsStrip";
import { SourceCards } from "../features/agentwatch/SourceCards";
import { ConsensusTable } from "../features/agentwatch/AgentTables";
import { QuoteDrawer } from "../features/agentwatch/QuoteDrawer";
import "../features/agentwatch/agent-watch.css";

export default function AgentWatchPage() {
  return <AgentWatch key={getLang()} />;
}

function AgentWatch() {
  const [rawCards, setCards] = useState<AgentSourceCard[] | null>(null);
  const [rawDetails, setDetails] = useState<AgentSourceDetail[]>([]);
  const [failed, setFailed] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [quote, setQuote] = useState<AgentRecord | null>(null);
  const [retrying, setRetrying] = useState<string[]>([]);
  const pending = useRef(new Set<string>());
  const signal = useRef<AbortSignal>();
  const { favorites } = useResearchInterests();

  useEffect(() => {
    const controller = new AbortController();
    signal.current = controller.signal;
    (async () => {
      try {
        const index = await fetchAgentWatchIndex(controller.signal);
        // Detail calls only for sources that hold rows; disabled or empty sources stay on their card message.
        const loaded = await Promise.all(
          index.sources
            .filter((card) => card.enabled && card.count > 0)
            .map((card) => fetchAgentWatchSource(card.source, controller.signal).catch(() => card.source)),
        );
        if (controller.signal.aborted) return;
        // Cards, odds and consensus appear together, so the odds strip and the consensus table never read "no data" while details load.
        setCards(index.sources);
        setDetails(loaded.filter((detail): detail is AgentSourceDetail => typeof detail !== "string"));
        setFailed(loaded.filter((detail): detail is string => typeof detail === "string"));
      } catch (failure) {
        if (!controller.signal.aborted)
          setError(failure instanceof Error ? failure.message : ui("Agent 观察数据暂时不可用。", "Agent Watch data is unavailable right now."));
      }
    })();
    return () => controller.abort();
  }, [attempt]);

  const retrySource = (source: string) => {
    if (pending.current.has(source)) return;
    pending.current.add(source);
    setRetrying([...pending.current]);
    const current = signal.current!;
    fetchAgentWatchSource(source, current).then((detail) => {
      if (current.aborted) return;
      setDetails((previous) => [...previous.filter((item) => item.source !== source), detail]);
      setFailed((previous) => previous.filter((item) => item !== source));
    }, () => {
      if (!current.aborted) toast(ui("明细加载失败，可重试", "Details unavailable; retry"), "error");
    }).finally(() => {
      pending.current.delete(source);
      if (!current.aborted) setRetrying([...pending.current]);
    });
  };

  // Labels and state copy follow the current language on every render; vendor names never reach the page.
  const cards = rawCards && rawCards.map(localizeHeader);
  const details = rawDetails.map(localizeHeader);
  const odds = ODDS_SOURCES.map((id) => details.find((detail) => detail.source === id))
    .map((detail) => (detail ? oddsGroup(detail) : null))
    .filter((group): group is OddsGroup => group !== null);
  const records = details.flatMap((detail) => detail.records);
  const consensus = consensusRows(records, favorites);

  return (
    <main className="agent-watch" aria-busy={rawCards === null && !error}>
      {error && <div className="aw-notice is-error"><StateLine kind="error" action={{ label: ui("重试", "Retry"), onClick: () => { setError(""); setAttempt(count => count + 1); } }}>{error}</StateLine></div>}
      {cards === null && !error && <>
        <StateLine kind="loading">{ui("正在读取观察数据…", "Loading market watch…")}</StateLine>
        <div className="aw-skeleton" aria-hidden="true">{Array.from({ length: 6 }, (_, index) => <span key={index} className="ui-skeleton" />)}</div>
      </>}
      {cards !== null && cards.length === 0 && <StateLine kind="empty">{ui("暂无观察数据，稍后刷新", "No market watch data; refresh later")}</StateLine>}
      {cards !== null && cards.length > 0 && (
        // Consensus leads the main column; the odds are the side column from 1180 and follow the consensus below it.
        <div className="aw-layout ui-skeleton-reveal">
          <ConsensusTable rows={consensus.rows} filtered={consensus.filtered} />
          <OddsStrip groups={odds} />
          <SourceCards cards={cards} failed={failed} retrying={retrying} onRetry={retrySource} onQuote={setQuote} />
        </div>
      )}
      <OverlayPresence>{quote && <QuoteDrawer record={quote} onClose={() => setQuote(null)} />}</OverlayPresence>
    </main>
  );
}
