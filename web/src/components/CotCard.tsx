import { useEffect, useState } from "react";
import { ChevronDown } from "lucide-react";
import { getLang, ui } from "../i18n";
import { cotRoot, fetchCot, type CotResponse } from "../lib/marketEvents";

// CFTC weekly positioning for ES and NQ. Renders nothing for other symbols or when the endpoint has no data.
export default function CotCard({ symbol }: { symbol: string }) {
  const root = cotRoot(symbol);
  const [cot, setCot] = useState<{ root: string; data: CotResponse } | null>(null);
  useEffect(() => {
    if (!root) return;
    const controller = new AbortController();
    fetchCot(root, controller.signal).then(
      (data) => !controller.signal.aborted && setCot(data && data.reports.length ? { root, data } : null),
      () => !controller.signal.aborted && setCot(null),
    );
    return () => controller.abort();
  }, [root]);
  if (!root || cot?.root !== root) return null;
  const { data } = cot;
  const locale = getLang() === "en" ? "en-US" : "zh-CN";
  const count = new Intl.NumberFormat(locale);
  const date = data.updatedAt.slice(0, 10);
  const signed = (value: number) => `${value > 0 ? "+" : ""}${count.format(value)}`;
  // An inspector section of its own, open by default; the summary carries the title the card heading used to.
  return (
    <details className="studio-disclosure studio-cot-disclosure" open>
      <summary>
        <span>{ui("COT 持仓", "COT positioning")}</span>
        {data.stale && <small>{ui("数据过期", "Data stale")}</small>}
        <ChevronDown size={15} />
      </summary>
    <article className={`ms-card ms-cot${data.stale ? " is-stale" : ""}`} data-metric="cot">
      <table>
        <thead>
          <tr>
            <th scope="col">{ui("日期", "Date")}</th>
            <th scope="col">{ui("净持仓", "Net")}</th>
            <th scope="col">{ui("周变化", "Change")}</th>
          </tr>
        </thead>
        <tbody>
          {data.reports.map((report) => (
            <tr key={report.date}>
              <td>{report.date}</td>
              <td>{count.format(report.net)}</td>
              <td className={report.netChange > 0 ? "ms-up" : report.netChange < 0 ? "ms-down" : undefined}>
                {signed(report.netChange)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {date && <span className="ms-cot-source"><time dateTime={date}>{date}</time></span>}
    </article>
    </details>
  );
}
