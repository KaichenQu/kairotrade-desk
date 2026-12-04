import { Clock3 } from "lucide-react";
import { ui } from "../../../i18n";
import type { DisclosureResponse } from "../../../lib/disclosures";
import { count, formatTime } from "../disclosureFormat";

export function DataFooter({ result, appliedSymbol }: { result: DisclosureResponse | null; appliedSymbol: string }) {
  return (
    <div className="dr-data-footer">
      <span>
        <Clock3 size={13} />
        {ui("采集时间：", "Collected: ")}{formatTime(result?.fetchedAt || null)}
      </span>
      {/* Leading spaces keep the parts separated in copied text; the flex gap spaces them visually. */}
      {result?.coverage && (
        <>
          {" "}<span>{ui(`匹配 ${count(result.coverage.matchedRows)} 条`, `Matched ${count(result.coverage.matchedRows)}`)}</span>
          {" "}<span>{ui(`已载入 ${count(result.coverage.displayedRows)} 条`, `Loaded ${count(result.coverage.displayedRows)}`)}</span>
        </>
      )}
      {result?.validatedAt && result.validatedAt !== result.fetchedAt && (
        <>{" "}<span>{ui("核验时间：", "Verified: ")}{formatTime(result.validatedAt)}</span></>
      )}
      {appliedSymbol && <>{" "}<span>{ui("标的：", "Ticker: ")}{appliedSymbol}</span></>}
    </div>
  );
}
