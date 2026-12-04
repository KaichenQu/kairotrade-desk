import { Drawer } from "../../components/ui/Drawer";
import { neutralLabel, withoutAttribution } from "../../lib/vendorNeutral";
import { ui } from "../../i18n";
import { formatDate, type AgentRecord } from "../../lib/agentWatch";

export function QuoteDrawer({ record, onClose }: { record: AgentRecord; onClose: () => void }) {
  return (
    <Drawer open title={neutralLabel(record.agent, ui("引文", "Quote"))} onClose={onClose} initialFocus=".ui-dialog-header h2" className="aw-drawer">
        <dl>
          {record.symbol && (
            <>
              <dt>{ui("标的", "Symbol")}</dt>
              <dd>{[record.symbol, record.direction].filter(Boolean).map((part, index) => <span key={index}>{part}</span>)}</dd>
            </>
          )}
          <dt>{ui("日期", "Date")}</dt>
          <dd>{formatDate(record.since || record.observedAt)}</dd>
        </dl>
        <blockquote>{withoutAttribution(record.text || "").trim() || "—"}</blockquote>
    </Drawer>
  );
}
