import { useEffect, useRef, type ReactNode } from "react";
import { Inspector } from "../../../components/ui/Inspector";
import { ui } from "../../../i18n";

// Section heads inside the inspector; pressing one while the sheet peeks opens the sheet.
const HEADS = "summary, .studio-context-toggle, .studio-dock-toggle";

// The shared Inspector (a column from 1180px, a bottom sheet with a grabber below) around the desk's own sections.
// The shared one raises the sheet from its InspectorSections only; the desk's heads keep their markup, so they press the grabber.
export default function DeskInspector({ children }: { children: ReactNode }) {
  const body = useRef<HTMLDivElement>(null);
  const grabber = () => body.current?.closest(".ui-inspector")?.querySelector<HTMLButtonElement>(".ui-inspector-grabber") ?? null;
  // Only below 1180px is the grabber shown; there aria-expanded is the sheet's state.
  const sheetState = () => {
    const button = grabber();
    if (!button || getComputedStyle(button).display === "none") return null;
    return button.getAttribute("aria-expanded") === "true" ? "open" : "peek";
  };
  // Back at peek the first section head is the one that shows.
  useEffect(() => {
    const aside = body.current?.closest<HTMLElement>(".ui-inspector");
    if (!aside) return;
    const observer = new MutationObserver(() => { if (!aside.hasAttribute("data-open")) aside.scrollTop = 0; });
    observer.observe(aside, { attributes: true, attributeFilter: ["data-open"] });
    return () => observer.disconnect();
  }, []);
  return (
    <Inspector label={ui("行情背景", "Market context")} className="studio-inspector">
      <div
        ref={body}
        className="studio-inspector-body"
        onClickCapture={event => { if (sheetState() === "peek" && (event.target as Element).closest(HEADS)) grabber()?.click(); }}
        // Keyboard focus that lands below the peek opens the sheet; pointer focus waits for the click so the head toggles in place.
        onFocusCapture={event => {
          const target = event.target as HTMLElement;
          if (sheetState() === "peek" && !target.matches(".studio-context-toggle") && target.matches(":focus-visible")) grabber()?.click();
        }}
        onKeyDown={event => {
          if (event.key !== "Escape" || event.defaultPrevented || sheetState() !== "open") return;
          event.preventDefault();
          const button = grabber();
          button?.click();
          button?.focus();
        }}
      >
        {children}
      </div>
    </Inspector>
  );
}
