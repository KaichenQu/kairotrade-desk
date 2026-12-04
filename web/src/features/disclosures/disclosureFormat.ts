import { ui, type Lang } from "../../i18n";
import type {
  DisclosureDataset,
  DisclosureInsights,
} from "../../lib/disclosures";

const NAMES = {
  congress: (lang?: Lang) => ui("国会交易", "Congress trades", lang),
  insiders: (lang?: Lang) => ui("内部人交易", "Insider trades", lang),
  offexchange: (lang?: Lang) => ui("场外成交", "Off-exchange volume", lang),
};
export const datasetName = (dataset: DisclosureDataset, lang?: Lang) => NAMES[dataset](lang);
const locale = () => ui("zh-CN", "en-US");
export const count = (value: number) => value.toLocaleString(locale());

export function formatDate(value: string | null) {
  return value ? value.slice(0, 10) : ui("未提供", "Not provided");
}
export function formatTime(value: string | null) {
  return value ? new Date(value).toLocaleString(locale()) : ui("尚未读取", "Not loaded yet");
}
export function roleName(value: string) {
  if (/^(house|representatives)$/i.test(value)) return ui("众议院", "House");
  if (/^senate$/i.test(value)) return ui("参议院", "Senate");
  return value;
}

export function insightResearchLink(
  insights: DisclosureInsights,
  ticker: DisclosureInsights["tickers"][number],
) {
  const period =
    insights.window.basis === "transaction_date"
      ? ui(`交易日期 ${insights.window.startDate} 至 ${insights.window.endDate}（UTC 自然日）`, `Transaction dates ${insights.window.startDate} to ${insights.window.endDate} (UTC calendar days)`)
      : insights.window.sourcePeriod || ui("交易日期未提供", "Transaction dates unavailable");
  const facts =
    insights.dataset === "offexchange"
      ? ui(
          `场外卖空成交量 ${ticker.observedShortVolume?.toLocaleString(locale()) ?? ui("未提供", "not provided")} 股，场外总成交量 ${ticker.observedTotalVolume?.toLocaleString(locale()) ?? ui("未提供", "not provided")} 股，卖空成交占比 ${ticker.shortVolumePercent != null ? `${ticker.shortVolumePercent.toFixed(1)}%` : ui("无法计算", "not computable")}。卖空成交量不是未平仓空头数量，不代表看空方向或净资金流。`,
          `Off-exchange short volume ${ticker.observedShortVolume?.toLocaleString(locale()) ?? "not provided"} shares, total off-exchange volume ${ticker.observedTotalVolume?.toLocaleString(locale()) ?? "not provided"} shares, short volume share ${ticker.shortVolumePercent != null ? `${ticker.shortVolumePercent.toFixed(1)}%` : "not computable"}. Short volume is not open short interest and does not show bearish direction or net flow.`,
        )
      : ui(
          `买入 ${ticker.buyEvents} 笔、卖出 ${ticker.sellEvents} 笔，共 ${ticker.totalEvents} 笔记录，涉及 ${ticker.actorCount} 位申报主体。`,
          `${ticker.buyEvents} ${ticker.buyEvents === 1 ? "buy" : "buys"} and ${ticker.sellEvents} ${ticker.sellEvents === 1 ? "sell" : "sells"}, ${ticker.totalEvents} ${ticker.totalEvents === 1 ? "record" : "records"} in total from ${ticker.actorCount} ${ticker.actorCount === 1 ? "filer" : "filers"}.`,
        );
  const question = [
    ui(`研究 ${ticker.ticker}：请结合以下公开披露样本与当前价格结构，区分事实、判断及需要进一步核实的信息。`, `Research ${ticker.ticker}: use the public disclosure sample below with the current price structure, and separate facts, judgements and what still needs checking.`),
    ui(`数据集：${datasetName(insights.dataset)}。窗口：${period}。`, `Dataset: ${datasetName(insights.dataset)}. Window: ${period}.`),
    ui(`统计事实：${facts}`, `Statistics: ${facts}`),
    ...(ticker.interpretation ? [ui(`已有解读：${ticker.interpretation}`, `Existing reading: ${ticker.interpretation}`)] : []),
    ui("请说明这些记录能支持哪些观察，以及披露延迟、样本限制与价格结构的失效条件。", "Explain which observations these records support, plus disclosure lag, sample limits and what would invalidate the price structure."),
  ]
    .join("\n")
    .slice(0, 1950);
  return `/research?${new URLSearchParams({ symbol: ticker.ticker, question }).toString()}`;
}

// Per-row research entry; the off-exchange wording separates short volume from open short interest.
export function rowResearchLink(dataset: DisclosureDataset, ticker: string) {
  const question = dataset === "offexchange"
    ? ui(`研究 ${ticker} 的价格结构与场外成交背景，请区分卖空成交量和未平仓空头数量，并说明实际取得的数据。`, `Research ${ticker}: price structure and off-exchange volume context. Separate short volume from open short interest and state the data actually retrieved.`)
    : ui(`研究 ${ticker}：核对相关公开披露、价格结构与风险。请区分已取得的数据和需要额外验证的信息。`, `Research ${ticker}: check the related public disclosures, price structure and risks. Separate the data retrieved from what needs extra verification.`);
  return `/research?symbol=${encodeURIComponent(ticker)}&question=${encodeURIComponent(question)}`;
}

export function openSourceDetails() {
  const details = document.getElementById("disclosure-source-details");
  if (details instanceof HTMLDetailsElement) {
    const grabber = details.closest(".ui-inspector")?.querySelector<HTMLButtonElement>('.ui-inspector-grabber[aria-expanded="false"]');
    grabber?.click();
    details.open = true;
  }
}
