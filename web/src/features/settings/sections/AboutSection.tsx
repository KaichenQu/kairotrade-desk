import { Laptop } from "lucide-react";

export default function AboutSection({ text, version }: { text: (zh: string, en: string) => string; version: string }) {
  return (
    <section
      className="settings-section"
      aria-label={text("应用信息", "App information")}
    >
      <div className="settings-row settings-identity">
        <span className="settings-identity-mark" aria-hidden="true">
          <Laptop size={22} />
        </span>
        <h3>KairoTrade</h3>
      </div>
      <div className="settings-row">
        <span className="settings-row-label">{text("版本", "Version")}</span>
        <span className="settings-row-value settings-mono">
          {version}
        </span>
      </div>
      <div className="settings-row">
        <span className="settings-row-label">{text("构建", "Build")}</span>
        <span className="settings-row-value settings-mono">
          {__APP_SHA__.slice(0, 7)}
        </span>
      </div>
      <div className="settings-row settings-row-stack">
        <span className="settings-row-label">{text("开源许可", "Open source")}</span>
        <p>
          TradingView Lightweight Charts™ Copyright (с) 2024 TradingView, Inc.{" "}
          <a href="https://www.tradingview.com/" target="_blank" rel="noopener noreferrer">tradingview.com</a>
        </p>
      </div>
    </section>
  );
}
