import { ui } from "../i18n";
import { providerLabel, useResearchProvider } from "../lib/localModel";

interface FooterProps {
  connected: boolean;
  exchange: string;
}

function Footer({ connected, exchange }: FooterProps) {
  const provider = useResearchProvider();
  return (
    <footer className="statusbar">
      <div className="sb-item">
        <span className={`sb-dot${connected ? " on" : ""}`} />
        <span>
          {ui("实时推送：", "Live updates: ")}
          <b>{connected ? ui("开", "On") : ui("关", "Off")}</b>
        </span>
      </div>
      <div className="sb-item">
        <span>
          {ui("市场：", "Market: ")}
          <b>{exchange}</b>
        </span>
      </div>
      <div className="sb-item sb-right">
        <span>
          {ui("分析模型：", "Analysis model: ")}
          <b>{providerLabel(provider)}</b>
        </span>
      </div>
    </footer>
  );
}

export default Footer;
