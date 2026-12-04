import { Section } from "../../components/ui/Section";
import { StateLine } from "../../components/ui/StateLine";
import CompanyLogo from "../../components/CompanyLogo";
import { ui } from "../../i18n";
import { formatDate, type ConsensusRow } from "../../lib/agentWatch";

export function ConsensusTable({ rows, filtered }: { rows: ConsensusRow[]; filtered: boolean }) {
  return (
    <div className="aw-section aw-consensus"><Section as="div" variant="region" title={ui("标的共识", "Consensus by symbol")} titleId="aw-consensus-title" actions={filtered ? <span className="ui-badge aw-badge">{ui("自选", "Watchlist")}</span> : undefined}>
      {rows.length === 0 ? (
        <StateLine kind="empty">{ui("暂无带方向的标的记录。", "No records with a symbol and direction yet.")}</StateLine>
      ) : (
        <div className="aw-table-wrap" tabIndex={0} role="region" aria-labelledby="aw-consensus-title">
          <table className="ui-table" data-stack="600">
            <thead>
              <tr>
                <th scope="col">{ui("标的", "Symbol")}</th>
                <th scope="col" data-numeric>{ui("看多", "Long")}</th>
                <th scope="col" data-numeric>{ui("看空", "Short")}</th>
                <th scope="col">{ui("最早建仓", "Earliest entry")}</th>
                <th scope="col" data-numeric>{ui("浮动盈亏", "Unrealized P&L")}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.symbol}>
                  <td><span className="aw-symbol"><CompanyLogo symbol={row.symbol} />{row.symbol}</span></td>
                  <td data-numeric className={`${row.long ? " up" : ""}`} data-label={ui("看多", "Long")}>{row.long}</td>
                  <td data-numeric className={`${row.short ? " dn" : ""}`} data-label={ui("看空", "Short")}>{row.short}</td>
                  <td data-label={ui("最早建仓", "Earliest entry")}>{formatDate(row.since)}</td>
                  <td data-numeric data-label={ui("浮动盈亏", "Unrealized P&L")} className={`aw-pnl${row.pnl === null || row.pnl === 0 ? "" : row.pnl > 0 ? " up" : " dn"}`}>{row.pnl === null ? "—" : row.pnl.toLocaleString(ui("zh-CN", "en-US"), { style: "currency", currency: "USD", maximumFractionDigits: 0 })}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Section></div>
  );
}
