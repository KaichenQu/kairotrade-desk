import { Inspector, InspectorSection } from "./ui/Inspector";
import { StatTile, StatTiles } from "./ui/StatTile";
import { StateLine } from "./ui/StateLine";
import { useEffect, useRef, useState } from "react";
import { ui } from "../i18n";
import { apiJSON } from "../lib/apiOrigin";
import { NeedCreditsError, streamChatAPI } from "../lib/api";
import { getResearchProvider } from "../lib/localModel";
import { useCredits } from "../contexts/CreditsContext";
import { GROUP_TITLES, formatR, formatRR, formatRate, groupLabel, reviewPrompt, type GroupKind, type JournalStats as Stats } from "../lib/journalStats";
import { Button } from "./ui/button";
import { Select, SelectOption } from "./ui/Select";
import ResearchAnswer from "./ResearchAnswer";

type View = GroupKind | "confidence";

// Two parts placed by the journal workspace grid: the summary tiles across the top, the grouped table and the review
// in the inspector column. The wrapper is `display: contents`, so both stay inside `.journal-stats`.
export default function JournalStats({ zh, refresh }: { zh: boolean; refresh: number }) {
  const { triggerOutOfCredits } = useCredits();
  const [stats, setStats] = useState<Stats | null>(null);
  const [failed, setFailed] = useState(false);
  const [view, setView] = useState<View>("byWeekday");
  const [review, setReview] = useState("");
  const [reviewing, setReviewing] = useState(false);
  const [reviewError, setReviewError] = useState("");
  const request = useRef<AbortController | null>(null);

  useEffect(() => {
    let active = true;
    setFailed(false);
    apiJSON<Stats>("/api/journal/stats").then(
      (value) => active && setStats(value),
      () => active && setFailed(true),
    );
    return () => {
      active = false;
    };
  }, [refresh]);
  useEffect(() => () => request.current?.abort(), []);

  const runReview = async () => {
    if (!stats || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setReviewing(true);
    setReviewError("");
    setReview("");
    let text = "";
    try {
      await streamChatAPI(
        { messages: [{ role: "user", content: reviewPrompt(stats, zh) }], mode: "chat", model: "kairo-low" },
        (chunk) => {
          text += chunk;
          setReview(text);
        },
        controller.signal,
      );
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof NeedCreditsError) {
        setReviewError(ui("研究额度不足", "Insufficient credits"));
        triggerOutOfCredits(error.balance, error.need, error.balanceUnits, error.needUnits);
      } else setReviewError(error instanceof Error && error.message ? error.message : ui("点评服务暂不可用，请稍后重试。", "The review service is unavailable. Try again shortly."));
    } finally {
      if (request.current === controller) {
        request.current = null;
        setReviewing(false);
      }
    }
  };

  const provider = getResearchProvider();
  const cost =
    provider === "server" ? ui("消耗 1 次对话", "Uses 1 chat") : provider === "kairo-high" ? ui("消耗 1 次 kairo-high", "Uses 1 kairo-high chat") : ui("自有额度", "Your own quota");
  const rows =
    !stats ? [] : view === "confidence"
      ? stats.confidenceCalibration.map((c) => ({ key: c.bucket, label: c.bucket, count: c.count, winRate: c.winRate, avgRR: undefined }))
      : stats[view].map((g) => ({ key: g.key, label: groupLabel(view, g.key, zh), count: g.count, winRate: g.winRate, avgRR: g.avgRR as number | null | undefined }));
  const summary: [string, string][] = stats
    ? [
        [ui("笔记", "Notes"), String(stats.total)],
        [ui("已结束", "Closed"), String(stats.closed)],
        [ui("胜率", "Win rate"), formatRate(stats.winRate)],
        [ui("平均计划盈亏比", "Avg planned R:R"), formatRR(stats.avgRR)],
        [ui("计划期望值", "Planned expectancy"), formatR(stats.expectancyPlanned)],
      ]
    : [];

  return (
    <div className="journal-stats">
      {stats && stats.total > 0 ? (
        <div className="journal-stats-summary"><StatTiles label={ui("统计概览", "Statistics overview")}>{summary.map(([label, value], index) => <StatTile key={label} label={label} value={value} direction={index === 4 && stats.expectancyPlanned != null ? stats.expectancyPlanned > 0 ? "up" : stats.expectancyPlanned < 0 ? "down" : "flat" : undefined} />)}</StatTiles></div>
      ) : !stats && !failed ? (
        <div className="journal-stats-summary"><StatTiles label={ui("统计概览", "Statistics overview")}>{[ui("笔记", "Notes"), ui("已结束", "Closed"), ui("胜率", "Win rate"), ui("平均计划盈亏比", "Avg planned R:R"), ui("计划期望值", "Planned expectancy")].map(label => <StatTile key={label} label={label} value="—" loading />)}</StatTiles></div>
      ) : null}
      <Inspector className="journal-stats-detail" label={ui("分组统计", "Grouped statistics")}><InspectorSection title={ui("统计", "Statistics")} defaultOpen>
        <header className="ui-section-header">
          {stats && stats.total > 0 && <div className="ui-section-actions journal-stats-actions">
            <Select aria-label={ui("统计分组", "Group by")} value={view} onValueChange={value => setView(value as View)}>
              {(Object.keys(GROUP_TITLES) as GroupKind[]).map(kind => <SelectOption key={kind} value={kind}>{GROUP_TITLES[kind]()}</SelectOption>)}
              <SelectOption value="confidence">{ui("信心校准", "Confidence calibration")}</SelectOption>
            </Select>
          </div>}
        </header>
        {failed ? <StateLine kind="error">{ui("无法加载统计，稍后重试", "Statistics unavailable; try again")}</StateLine> : !stats ? <StateLine kind="loading">{ui("加载中…", "Loading…")}</StateLine> : stats.total === 0 ? <StateLine kind="empty">{ui("暂无可统计的交易笔记", "No trade notes to analyse yet")}</StateLine> : <>
          {stats.truncated && stats.window && <p className="journal-stats-window" role="note">{ui(`仅统计最近 ${stats.window.notes} 条`, `Only the latest ${stats.window.notes} notes are counted`)}</p>}
          <div className="journal-stats-table"><table className="ui-table" data-density="dense" data-stack="600">
            <thead><tr><th>{view === "confidence" ? ui("信心", "Confidence") : GROUP_TITLES[view]()}</th><th>{ui("笔数", "Notes")}</th><th>{ui("胜率", "Win rate")}</th>{view !== "confidence" && <th>{ui("平均盈亏比", "Avg R:R")}</th>}</tr></thead>
            <tbody>{rows.map(row => <tr key={row.key}><td>{row.label}</td><td data-numeric data-label={ui("笔数", "Notes")}>{row.count}</td><td data-numeric data-label={ui("胜率", "Win rate")}>{formatRate(row.winRate)}</td>{row.avgRR !== undefined && <td data-numeric data-label={ui("平均盈亏比", "Avg R:R")}>{formatRR(row.avgRR)}</td>}</tr>)}</tbody>
          </table></div>
          <div className="journal-stats-review-bar">
            <Button variant="outline" size="sm" aria-busy={reviewing} onClick={() => void runReview()}>{reviewing ? ui("点评中…", "Reviewing…") : ui("AI 点评", "AI review")}</Button>
            <span className="journal-stats-cost">{cost}</span>
          </div>
          {reviewError && <StateLine kind="error">{reviewError}</StateLine>}
          {review && <div className="journal-stats-review" aria-live="polite"><ResearchAnswer text={review} complete={!reviewing} /></div>}
        </>}
      </InspectorSection></Inspector>
    </div>
  );
}
