import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { ui } from "../i18n";
import { PageHeader } from "./ui/PageHeader";
import { StateLine } from "./ui/StateLine";
import "../styles/research-watch.css";

const AgentWatchPage = lazy(() => import("./AgentWatchPage"));
const DisclosureResearch = lazy(() => import("./DisclosureResearch"));
const TABS = ["agent", "disclosures"] as const;
type Tab = typeof TABS[number];

export default function ResearchWatchPage() {
  const [params, setParams] = useSearchParams();
  const active: Tab = params.get("tab") === "disclosures" ? "disclosures" : "agent";
  const panelsRef = useRef<HTMLDivElement>(null);
  const [visited, setVisited] = useState<Tab[]>([active]);
  useEffect(() => {
    setVisited(previous => previous.includes(active) ? previous : [...previous, active]);
  }, [active]);
  useLayoutEffect(() => {
    let closed = false;
    for (const dialog of panelsRef.current?.querySelectorAll<HTMLDialogElement>('[hidden] dialog[open]') ?? []) {
      // Native modal dialogs stay in the top layer even when their panel is hidden.
      dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
      dialog.close();
      closed = true;
    }
    if (closed) document.getElementById(`watch-tab-${active}`)?.focus();
  }, [active]);
  const select = (tab: Tab) => {
    if (tab === active) return;
    setParams(previous => {
      const next = new URLSearchParams(previous);
      next.set("tab", tab);
      return next;
    });
  };
  return (
    <section className="research-watch" aria-label={ui("研究观察", "Research watch")}>
      <PageHeader tabs={<div className="research-watch-tabs" role="tablist" aria-label={ui("研究观察", "Research watch")}>
        {TABS.map((tab, index) => (
          <button
            key={tab}
            id={`watch-tab-${tab}`}
            role="tab"
            aria-selected={active === tab}
            aria-controls={`watch-panel-${tab}`}
            tabIndex={active === tab ? 0 : -1}
            onClick={() => select(tab)}
            onKeyDown={event => {
              const next = event.key === "Home" ? 0 : event.key === "End" ? 1
                : event.key === "ArrowRight" || event.key === "ArrowLeft" ? 1 - index : null;
              if (next === null) return;
              event.preventDefault();
              select(TABS[next]);
              document.getElementById(`watch-tab-${TABS[next]}`)?.focus();
            }}
          >
            {tab === "agent" ? ui("Agent 观察", "Agent Watch") : ui("披露研究", "Disclosures")}
          </button>
        ))}
      </div>} />
      <div ref={panelsRef} className="research-watch-panels">
        {TABS.map(tab => (
          <div
            key={tab}
            id={`watch-panel-${tab}`}
            role="tabpanel"
            aria-labelledby={`watch-tab-${tab}`}
            hidden={active !== tab}
            ref={element => { if (element) element.inert = active !== tab; }}
            className="research-watch-panel"
          >
            {(active === tab || visited.includes(tab)) && (
              <Suspense fallback={<StateLine kind="loading">{ui("正在加载…", "Loading…")}</StateLine>}>
                {tab === "agent" ? <AgentWatchPage /> : <DisclosureResearch />}
              </Suspense>
            )}
          </div>
        ))}
      </div>
    </section>
  );
}
