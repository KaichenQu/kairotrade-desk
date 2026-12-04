import type { LocalResearchData } from "../hooks/useLocalResearchData";
import ConfirmDialog from "../../../components/ConfirmDialog";
import { OverlayPresence } from "../../../components/ui/OverlayPresence";

export default function DataSection({ text, data }: {
  text: (zh: string, en: string) => string;
  // Owned by the modal so the cleared state survives switching sections.
  data: LocalResearchData;
}) {
  const { storageCounts, clearState, setClearState, handleClearLocalData } = data;
  return (
    <section
      className="settings-section"
      aria-label={text("数据设置", "Data settings")}
    >
      <div className="settings-row">
        <span className="settings-row-label">{text("研究记录", "Research history")}</span>
        <span className="settings-row-value">
          {storageCounts.research} {text("条", "records")}
        </span>
      </div>
      <button type="button" className="settings-row settings-row-action is-danger" onClick={() => setClearState("confirm")}>
        {text("清除本机研究数据", "Clear local research data")}
      </button>
      <OverlayPresence>{clearState === "confirm" && (
        <ConfirmDialog
          title={text("清除本机研究数据？", "Clear local research data?")}
          body={text("清除本浏览器中本账户的研究记录和自选收藏，其他设备和云端数据保留。清除后无法恢复。", "Clears this account's research history and watchlist favourites in this browser; other devices and cloud data stay. This cannot be undone.")}
          confirmLabel={text("确认清除", "Confirm clear")}
          onCancel={() => setClearState("idle")}
          onConfirm={handleClearLocalData}
        />
      )}</OverlayPresence>
      {clearState === "done" && (
        <p className="settings-test-result ok" role="status">
          {text("已清除本机研究数据。", "Local research data cleared.")}
        </p>
      )}
    </section>
  );
}
