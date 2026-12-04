import { Section } from "../../components/ui/Section";
import { StateLine } from "../../components/ui/StateLine";
import { neutralLabel, withoutAttribution } from "../../lib/vendorNeutral";
import { ui } from "../../i18n";
import { formatTime, type OddsGroup } from "../../lib/agentWatch";

export function OddsStrip({ groups }: { groups: OddsGroup[] }) {
  return (
    <div className="aw-section aw-odds-section"><Section variant="region" title={ui("联储利率赔率", "Fed rate odds")} titleId="aw-odds-title">
      {groups.length === 0 ? (
        <StateLine kind="empty">{ui("暂无赔率数据。", "No odds data yet.")}</StateLine>
      ) : (
        <div className="aw-odds">
          {groups.map((group) => {
            return (
              <article key={group.source} className="aw-odds-group" data-source={group.source}><Section variant="region" title={group.label}>{group.title && <span className="aw-event-title">{withoutAttribution(group.title).trim()}</span>}
                <ul>
                  {group.rows.map((row) => {
                    const percent = Math.round((row.score ?? 0) * 1000) / 10;
                    return (
                      <li key={row.id}>
                        <span className="aw-odds-name">{neutralLabel(row.agent, "—")}</span>
                        <span className="aw-bar" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent} aria-label={neutralLabel(row.agent, "—")}>
                          <span style={{ width: `${percent}%` }} />
                        </span>
                        <span className="aw-odds-value">{percent.toFixed(1)}%</span>
                      </li>
                    );
                  })}
                </ul>
                <div className="aw-foot">
                  <time dateTime={group.observedAt || undefined}>{formatTime(group.observedAt)}</time>
                </div>
              </Section></article>
            );
          })}
        </div>
      )}
    </Section></div>
  );
}
