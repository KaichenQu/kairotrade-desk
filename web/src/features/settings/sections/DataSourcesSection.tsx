import { StateLine } from "../../../components/ui/StateLine";
import { useEffect, useState } from "react";
import { apiJSON } from "../../../lib/apiOrigin";

type Text = (zh: string, en: string) => string;
type Group = "market" | "news" | "official" | "disclosures" | "agents";
interface DataSource {
  id: string;
  group: Group;
  label: string;
  labelEn: string;
  cadenceSeconds: number;
  updatedAt: string | null;
  stale: boolean;
  enabled: boolean;
}

const GROUPS: [Group, (text: Text) => string][] = [
  ["market", (text) => text("行情", "Market")],
  ["news", (text) => text("新闻", "News")],
  ["official", (text) => text("宏观与官方数据", "Macro & official")],
  ["disclosures", (text) => text("披露", "Disclosures")],
  ["agents", (text) => text("Agent 观察", "Agent watch")],
];

function cadence(seconds: number, text: Text) {
  if (seconds < 3600) return text(`每 ${seconds / 60} 分钟`, `Every ${seconds / 60} min`);
  return text(`每 ${seconds / 3600} 小时`, `Every ${seconds / 3600} h`);
}

function ago(value: string, text: Text) {
  const minutes = Math.max(0, Math.floor((Date.now() - Date.parse(value)) / 60000));
  if (minutes < 1) return text("刚刚", "Just now");
  if (minutes < 60) return text(`${minutes} 分钟前`, `${minutes} min ago`);
  if (minutes < 1440) return text(`${Math.floor(minutes / 60)} 小时前`, `${Math.floor(minutes / 60)} h ago`);
  return text(`${Math.floor(minutes / 1440)} 天前`, `${Math.floor(minutes / 1440)} d ago`);
}

export default function DataSourcesSection({ text }: { text: Text }) {
  const [sources, setSources] = useState<DataSource[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    apiJSON<{ sources: DataSource[] }>("/api/data-sources", { signal: controller.signal }, { signIn: false })
      .then((value) => setSources(value.sources))
      .catch(() => {
        if (!controller.signal.aborted) setFailed(true);
      });
    return () => controller.abort();
  }, [attempt]);

  const columns = [text("数据", "Data"), text("刷新频率", "Refresh"), text("最近更新", "Updated")];
  return (
    <section className="settings-section settings-sources" aria-label={text("数据状态", "Data status")} aria-busy={!sources && !failed}>
      {failed ? (
        <StateLine kind="error" action={{ label: text("重试", "Retry"), onClick: () => { setFailed(false); setAttempt((value) => value + 1); } }}>
          {text("暂时无法读取数据状态。", "Data status is unavailable right now.")}
        </StateLine>
      ) : !sources ? (
        <StateLine kind="loading">{text("正在读取数据状态…", "Loading data status…")}</StateLine>
      ) : (
        GROUPS.map(([group, label]) => {
          const rows = sources.filter((row) => row.group === group);
          if (!rows.length) return null;
          return (
            <div className="settings-sources-group" key={group} data-group={group}>
              <h3>{label(text)}</h3>
              <table className="settings-sources-table">
                <thead>
                  <tr>
                    {columns.map((name) => (
                      <th scope="col" key={name}>
                        {name}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row) => (
                    <tr key={row.id} data-source-id={row.id}>
                      <th scope="row">
                        {text(row.label, row.labelEn || row.label)}
                      </th>
                      <td>{cadence(row.cadenceSeconds, text)}</td>
                      <td>
                        {!row.enabled ? (
                          <span className="settings-sources-flag ui-badge">{text("未启用", "Not enabled")}</span>
                        ) : (
                          <>
                            {row.updatedAt ? (
                              <time dateTime={row.updatedAt} title={new Date(row.updatedAt).toLocaleString(text("zh-CN", "en-US"))}>
                                {ago(row.updatedAt, text)}
                              </time>
                            ) : (
                              "—"
                            )}
                            {row.stale && <span className="settings-sources-flag ui-badge" data-tone="warn">{text("已过期", "Stale")}</span>}
                          </>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          );
        })
      )}
    </section>
  );
}
