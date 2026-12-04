import { Link } from "react-router-dom";
import { ArrowRight } from "lucide-react";
import { ui } from "../../../i18n";
import type { DisclosureDataset } from "../../../lib/disclosures";
import { rowResearchLink } from "../disclosureFormat";

export function RowActions({ dataset, ticker }: { dataset: DisclosureDataset; ticker: string }) {
  return (
    <div className="dr-row-actions">
      <Link
        to={rowResearchLink(dataset, ticker)}
        aria-label={ui(`研究 ${ticker}`, `Research ${ticker}`)}
      >
        {ui("研究", "Research")}
        <ArrowRight size={12} />
      </Link>
    </div>
  );
}
