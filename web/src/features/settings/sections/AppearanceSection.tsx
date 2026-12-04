import { Check } from "lucide-react";
import type { ThemePreference } from "../../../contexts/ThemeContext";
import type { MarketColors } from "../../../contexts/MarketColorContext";

export default function AppearanceSection({ text, theme, selectTheme, marketColors, setMarketColors }: {
  text: (zh: string, en: string) => string;
  theme: ThemePreference;
  selectTheme: (theme: ThemePreference) => void;
  marketColors: MarketColors;
  setMarketColors: (value: MarketColors) => void;
}) {
  return (
    <section
      className="settings-section settings-appearance"
      aria-label={text("外观设置", "Appearance settings")}
    >
      <h3>{text("主题", "Theme")}</h3>
      <div className="settings-theme-options">
        {(["light", "dark", "system"] as const).map((value) => (
          <button
            className={`settings-theme-option${theme === value ? " is-selected" : ""}`}
            key={value}
            type="button"
            aria-pressed={theme === value}
            onClick={() => selectTheme(value)}
          >
            <span
              className={`settings-theme-preview preview-${value}`}
              aria-hidden="true"
            >
              <span />
              <span>
                <i />
                <i />
                <i />
              </span>
            </span>
            <span className="settings-theme-label">
              <span>
                {value === "light"
                  ? text("浅色", "Light")
                  : value === "dark"
                    ? text("深色", "Dark")
                    : text("跟随系统", "System")}
              </span>
              {theme === value && <Check size={16} />}
            </span>
          </button>
        ))}
      </div>
      <fieldset className="settings-market-colors">
        <legend>{text("涨跌配色", "Market colors")}</legend>
        <div className="settings-market-options">
          {(["us", "cn"] as const).map((value) => (
            <label className="settings-row" key={value}>
              <span className="settings-row-label">
                {value === "us"
                  ? text("绿涨红跌", "Green up, red down")
                  : text("红涨绿跌", "Red up, green down")}
              </span>
              <span
                className="settings-market-swatches"
                aria-hidden="true"
              >
                <span
                  className={`settings-market-swatch ${value === "us" ? "is-green" : "is-red"}`}
                />
                <span
                  className={`settings-market-swatch ${value === "us" ? "is-red" : "is-green"}`}
                />
              </span>
              <input
                type="radio"
                name="market-colors"
                value={value}
                checked={marketColors === value}
                onChange={() => setMarketColors(value)}
              />
            </label>
          ))}
        </div>
      </fieldset>
    </section>
  );
}
