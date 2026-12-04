import { Section } from "../../../components/ui/Section";
import { ChevronDown, Info } from "lucide-react";
import { ui } from "../../../i18n";
import { openSourceDetails } from "../disclosureFormat";

export function SourceDetails() {
  return (
    <Section variant="region"><details className="dr-source-details" id="disclosure-source-details" onToggle={event => { if (event.currentTarget.open) openSourceDetails(); }}>
      <summary className="ui-disclosure">
        <Info size={14} aria-hidden="true" />
        {ui("数据口径与采集", "Basis and collection")}
        <ChevronDown size={14} aria-hidden="true" />
      </summary>
      <div>
        <p>{ui("每日更新 2 次", "Updates twice daily")}</p>
      </div>
    </details></Section>
  );
}
