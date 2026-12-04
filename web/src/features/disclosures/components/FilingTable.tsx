import { Link } from "react-router-dom";
import CompanyLogo from "../../../components/CompanyLogo";
import { ui } from "../../../i18n";
import type { DisclosureDataset, DisclosureRow } from "../../../lib/disclosures";
import { count, datasetName, formatDate, roleName } from "../disclosureFormat";
import { RowActions } from "./RowActions";

// Hairline rows; below 768 each row wraps into labelled lines. Column order is fixed.
export function FilingTable({ rows, dataset }: { rows: DisclosureRow[]; dataset: DisclosureDataset }) {
  const tradeDate = ui("交易日期", "Trade date");
  return (
    <div className="dr-table-wrap" role="region" tabIndex={0} aria-label={ui(`${datasetName(dataset)}记录表`, `${datasetName(dataset)} records table`)}>
      <table className="ui-table" data-stack="768">
        <thead>
          <tr>
            <th scope="col">{ui("标的", "Ticker")}</th>
            {dataset === "offexchange" ? <>
              <th scope="col">{ui("成交日期", "Trade date")}</th><th scope="col" data-numeric>{ui("场外卖空成交量", "Off-exchange short volume")}</th><th scope="col" data-numeric>{ui("场外总成交量", "Off-exchange total volume")}</th><th scope="col" data-numeric>{ui("卖空成交占比", "Short volume share")}</th>
            </> : <>
            <th scope="col">{ui("披露主体", "Filer")}</th>
            <th scope="col">{ui("交易类型", "Trade type")}</th>
            <th scope="col" data-numeric>
              {dataset === "congress" ? ui("披露金额区间", "Disclosed amount range") : ui("申报股数", "Reported shares")}
            </th>
            <th scope="col">{tradeDate}</th>
            <th scope="col">{ui("披露日期", "Disclosure date")}</th>
            </>}
            <th scope="col">
              <span className="ui-visually-hidden">{ui("研究与数据源", "Research and source")}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.id}>
              <td>
                <Link
                  className="dr-ticker dr-symbol"
                  to={`/desk?symbol=${encodeURIComponent(row.ticker)}`}
                >
                  <CompanyLogo symbol={row.ticker} />
                  {row.ticker}
                </Link>
              </td>
              {dataset === "offexchange" ? <>
                <td data-label={ui("成交日期", "Trade date")}><time dateTime={row.transactionDate || undefined}>{formatDate(row.transactionDate)}</time></td>
                <td data-numeric data-label={ui("卖空量", "Short volume")}>{row.offexchangeShortVolume != null ? count(row.offexchangeShortVolume) : ui("未提供", "Not provided")}</td>
                <td data-numeric data-label={ui("总成交量", "Total volume")}>{row.offexchangeTotalVolume != null ? count(row.offexchangeTotalVolume) : ui("未提供", "Not provided")}</td>
                <td data-numeric className="dr-amount" data-label={ui("卖空成交占比", "Short volume share")}>{row.shortVolumePercent != null ? `${row.shortVolumePercent.toFixed(2)}%` : ui("不可计算", "Not computable")}</td>
              </> : <>
              <td className="dr-filer" data-label={ui("披露主体", "Filer")}>
                <strong>{row.actor}</strong>
                {row.role && (
                  <span className="dr-cell-note">
                    {roleName(row.role)}
                  </span>
                )}
              </td>
              <td data-label={ui("交易类型", "Trade type")}>
                <span
                  className={`dr-action dr-action-${row.action}`}
                >
                  {row.action === "buy"
                    ? ui("买入", "Buy")
                    : row.action === "sell"
                      ? ui("卖出", "Sell")
                      : row.rawAction || ui("其他", "Other")}
                </span>
              </td>
              <td data-numeric className="dr-amount" data-label={dataset === "congress" ? ui("金额", "Amount") : ui("股数", "Shares")}>
                {dataset === "congress"
                  ? row.amountRange || ui("未提供", "Not provided")
                  : row.shares !== null
                    ? ui(`${count(row.shares)} 股`, `${count(row.shares)} shares`)
                    : ui("未提供", "Not provided")}
              </td>
              <td data-label={tradeDate}>
                <time dateTime={row.transactionDate || undefined}>
                  {formatDate(row.transactionDate)}
                </time>
              </td>
              <td data-label={ui("披露", "Disclosed")}>
                <time dateTime={row.disclosureDate || undefined}>
                  {formatDate(row.disclosureDate)}
                </time>
                {row.disclosureTimeLabel && (
                  <span className="dr-cell-note">
                    {row.disclosureTimeLabel}
                  </span>
                )}
              </td>
              </>}
              <td className="dr-row-cell">
                <RowActions dataset={dataset} ticker={row.ticker} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
