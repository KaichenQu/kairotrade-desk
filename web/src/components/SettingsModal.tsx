import { useAccountAccess } from "../lib/accountAccess";
import { useEffect, useRef, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Database,
  Globe2,
  Info,
  Palette,
  RadioTower,
  SlidersHorizontal,
  UserRound,
  X,
} from "lucide-react";
import { getLang, setLang, type Lang } from "../i18n";
import { Dialog } from "./ui/Dialog";
import { OverlayPresence } from "./ui/OverlayPresence";
import { Button } from "./ui/button";
import ConfirmDialog from "./ConfirmDialog";
import { useTheme, type ThemePreference } from "../contexts/ThemeContext";
import { useMarketColors } from "../contexts/MarketColorContext";
import packageText from "../../package.json?raw";
import { useResearchProvider } from '../lib/localModel';
import { useByokForm } from "../features/settings/hooks/useByokForm";
import { useAccountActions } from "../features/settings/hooks/useAccountActions";
import { useLocalResearchData } from "../features/settings/hooks/useLocalResearchData";
import AppearanceSection from "../features/settings/sections/AppearanceSection";
import LanguageSection from "../features/settings/sections/LanguageSection";
import AccountSection from "../features/settings/sections/AccountSection";
import ModelSection from "../features/settings/sections/ModelSection";
import DataSection from "../features/settings/sections/DataSection";
import DataSourcesSection from "../features/settings/sections/DataSourcesSection";
import AboutSection from "../features/settings/sections/AboutSection";

export type Section =
  | "appearance"
  | "language"
  | "account"
  | "model"
  | "data"
  | "data-sources"
  | "about";
interface Props {
  onClose: () => void;
  lang?: Lang;
  onLanguageChange?: (lang: Lang) => void;
  onThemeChange?: (theme: ThemePreference) => void;
  userEmail?: string;
  onSignIn?: () => void;
  onSignOut?: () => void | Promise<void>;
  initialSection?: Section;
}
const VERSION = (JSON.parse(packageText) as { version: string }).version;
// Below this width the sheet fills the screen and the category list and a category's content take turns (settings.css).
const PHONE = "(max-width: 767px)";
const GROUPS: Section[][] = [["appearance", "language"], ["account", "model"], ["data", "data-sources"], ["about"]];

export default function SettingsModal({
  onClose,
  lang,
  onLanguageChange,
  onThemeChange,
  userEmail,
  onSignIn,
  onSignOut,
  initialSection = "appearance",
}: Props) {
  const themeContext = useTheme();
  const researchProvider = useResearchProvider();
  const { authenticated, preview } = useAccountAccess();
  const modelLocked = !authenticated && !preview;
  const { marketColors, setMarketColors } = useMarketColors();
  const [fallbackLang, setFallbackLang] = useState(getLang);
  const currentLang = lang || fallbackLang;
  // Sections take this rather than ui(): the modal re-renders on its own language prop.
  const text = (zh: string, en: string) => (currentLang === "zh" ? zh : en);
  const [section, setSection] = useState<Section>(initialSection);
  // Phones show the category list first; a deep link (account button, model shortcut) opens its detail directly.
  const [view, setView] = useState<"list" | "detail">(initialSection === "appearance" ? "list" : "detail");
  // The slide plays only when the user moves between the levels, never as the sheet opens.
  const [navigated, setNavigated] = useState(false);
  const layoutRef = useRef<HTMLDivElement>(null);
  const focusAfterView = useRef<string | null>(null);
  // Section state lives here, not in the sections: the body remounts per section and must keep drafts and results.
  const form = useByokForm(text, onClose);
  const accountActions = useAccountActions(text, userEmail, onSignOut);
  const localData = useLocalResearchData();
  const [redeemBusy, setRedeemBusy] = useState(false);
  const busy = redeemBusy || accountActions.signingOut;
  const sections = {
    appearance: { title: text("外观", "Appearance"), icon: Palette },
    language: { title: text("时间与语言", "Time & language"), icon: Globe2 },
    account: { title: text("账户", "Account"), icon: UserRound },
    model: { title: text("模型", "Model"), icon: SlidersHorizontal },
    data: { title: text("数据", "Data"), icon: Database },
    "data-sources": { title: text("数据状态", "Data status"), icon: RadioTower },
    about: { title: text("关于", "About"), icon: Info },
  } satisfies Record<Section, { title: string; icon: typeof Palette }>;

  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const requestClose = () => (form.dirty ? setConfirmDiscard(true) : onClose());
  useEffect(() => {
    if (!focusAfterView.current) return;
    layoutRef.current?.querySelector<HTMLElement>(focusAfterView.current)?.focus();
    focusAfterView.current = null;
  }, [view, section]);
  useEffect(() => {
    const dialog = layoutRef.current?.closest("dialog");
    if (!dialog) return;
    // Chrome can force-close a modal after a refused cancel without new user activation. Keep an active dirty form open.
    const reopen = () => { if (dialog.isConnected && !dialog.open && !dialog.inert) dialog.showModal(); };
    dialog.addEventListener("close", reopen);
    return () => dialog.removeEventListener("close", reopen);
  }, []);
  useEffect(() => {
    const dialog = layoutRef.current?.closest("dialog");
    if (!dialog || view !== "detail" || confirmDiscard) return;
    // Phones show the list and the detail in turn, so Escape in a section steps back to the list before it closes
    // anything. A cancelled keydown never becomes the dialog's cancel event. Listen on document: a closing select
    // restores focus a tick after it unmounts, and an Escape on body in that gap would otherwise close the dialog.
    const back = (event: KeyboardEvent) => {
      if (!dialog.open || event.key !== "Escape" || event.defaultPrevented || !matchMedia(PHONE).matches
        || dialog.querySelector("[data-app-select-content]")) return;
      event.preventDefault();
      backToList();
    };
    document.addEventListener("keydown", back);
    return () => document.removeEventListener("keydown", back);
  }, [view, confirmDiscard]);
  function openSection(next: Section) {
    setSection(next);
    setView("detail");
    setNavigated(true);
    // Only the phone layout hides the list; on wider screens the back button is hidden and focus stays on the category.
    focusAfterView.current = ".settings-back";
  }
  function backToList() {
    setView("list");
    setNavigated(true);
    focusAfterView.current = '[data-settings-nav][aria-current="page"]';
  }

  function selectLanguage(next: Lang) {
    setFallbackLang(next);
    if (onLanguageChange) onLanguageChange(next);
    else setLang(next);
  }
  function selectTheme(next: ThemePreference) {
    if (onThemeChange) onThemeChange(next);
    else themeContext.setTheme(next);
  }

  const title = sections[section].title;
  const closeLabel = text("关闭设置", "Close settings");
  const closeButton = (className: string) => (
    <Button className={className} variant="ghost" size="icon" onClick={requestClose} disabled={busy} aria-label={closeLabel} title={closeLabel}>
      <X size={20} aria-hidden="true" />
    </Button>
  );
  return (
    <Dialog
      open
      onClose={onClose}
      title={text("设置", "Settings")}
      titleHidden
      closeButton={false}
      size="xl"
      dismissible={!form.dirty && !busy && localData.clearState !== "confirm"}
      initialFocus='[data-settings-nav][aria-current="page"]'
      className="settings-dialog material-float"
    >
      <div ref={layoutRef} className="settings-layout" data-view={view} data-navigated={navigated || undefined}>
        <aside className="settings-rail">
          <header className="settings-rail-header">
            <p className="settings-rail-title" aria-hidden="true">{text("设置", "Settings")}</p>
            {/* Phones only: the list level has no content header, so it carries its own close. */}
            {closeButton("settings-rail-close")}
          </header>
          <nav
            className="settings-navigation"
            aria-label={text("设置分类", "Settings categories")}
          >
            {GROUPS.map((group) => (
              <div className="settings-nav-group" key={group[0]}>
                {group.map((id) => {
                  const Icon = sections[id].icon;
                  return (
                    <button
                      key={id}
                      type="button"
                      data-settings-nav
                      aria-current={section === id ? "page" : undefined}
                      onClick={() => openSection(id)}
                    >
                      <Icon size={18} aria-hidden="true" />
                      <span>{sections[id].title}</span>
                      <ChevronRight className="settings-nav-chevron" size={16} aria-hidden="true" />
                    </button>
                  );
                })}
              </div>
            ))}
          </nav>
          <span className="settings-rail-version">
            KairoTrade <span>{VERSION}</span>
          </span>
        </aside>
        <div className="settings-content">
          <header className="settings-content-header">
            <Button
              className="settings-back"
              variant="ghost"
              size="icon"
              onClick={backToList}
              aria-label={text("返回设置分类", "Back to settings categories")}
              title={text("返回", "Back")}
            >
              <ChevronLeft size={22} aria-hidden="true" />
            </Button>
            <h2>{title}</h2>
            {closeButton("settings-close")}
          </header>
          <div className="settings-content-body" key={section}>
            {section === "appearance" && (
              <AppearanceSection text={text} theme={themeContext.preference} selectTheme={selectTheme} marketColors={marketColors} setMarketColors={setMarketColors} />
            )}
            {section === "language" && (
              <LanguageSection text={text} currentLang={currentLang} selectLanguage={selectLanguage} />
            )}
            {section === "account" && (
              <AccountSection text={text} userEmail={userEmail} onSignIn={onSignIn} onSignOut={onSignOut} onClose={onClose} actions={accountActions} />
            )}
            {section === "model" && (
              <ModelSection form={form} text={text} researchProvider={researchProvider} authenticated={authenticated} modelLocked={modelLocked} onRedeemPending={setRedeemBusy} />
            )}
            {section === "data" && <DataSection text={text} data={localData} />}
            {section === "data-sources" && <DataSourcesSection text={text} />}
            {section === "about" && <AboutSection text={text} version={VERSION} />}
          </div>
        </div>
        {/* Outside .settings-content: the list level hides it, and the rail close can ask too. */}
        <OverlayPresence>{confirmDiscard && (
          <ConfirmDialog
            title={text("放弃未保存的修改？", "Discard unsaved changes?")}
            body={text("模型设置里的修改会丢失", "Your model changes will be lost")}
            cancelLabel={text("继续编辑", "Keep editing")}
            confirmLabel={text("放弃修改", "Discard changes")}
            onCancel={() => setConfirmDiscard(false)}
            onConfirm={onClose}
          />
        )}</OverlayPresence>
      </div>
    </Dialog>
  );
}
