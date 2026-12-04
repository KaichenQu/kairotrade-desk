import { Select, SelectOption } from "../../../components/ui/Select";
import type { Lang } from "../../../i18n";

export default function LanguageSection({ text, currentLang, selectLanguage }: {
  text: (zh: string, en: string) => string;
  currentLang: Lang;
  selectLanguage: (lang: Lang) => void;
}) {
  const browserTimeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return (
    <section
      className="settings-section"
      aria-label={text(
        "时间与语言设置",
        "Time and language settings",
      )}
    >
      <div className="settings-row">
        <span className="settings-row-label">{text("显示语言", "Display language")}</span>
        <Select
          className="settings-select settings-language-select"
          aria-label={text("显示语言", "Display language")}
          value={currentLang}
          onValueChange={(selectedValue) =>
            selectLanguage(selectedValue as Lang)
          }
        >
          <SelectOption value="zh">{text("简体中文", "Simplified Chinese")}</SelectOption>
          <SelectOption value="en">{text("English", "English")}</SelectOption>
        </Select>
      </div>
      <div className="settings-row">
        <span className="settings-row-label">{text("浏览器时区", "Browser time zone")}</span>
        <span className="settings-row-value">{browserTimeZone}</span>
      </div>
      <div className="settings-row">
        <span className="settings-row-label">{text("图表时区", "Chart time zone")}</span>
        <span className="settings-row-value">
          {text("纽约", "New York")}
        </span>
      </div>
      <div className="settings-row">
        <span className="settings-row-label">{text("交易台时钟", "Desk clock")}</span>
        <span className="settings-row-value">
          {text("洛杉矶", "Los Angeles")}
        </span>
      </div>
    </section>
  );
}
