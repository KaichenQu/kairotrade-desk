import { ui, type Lang } from './i18n';
import { lazy, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import {
  Activity,
  ChartNoAxesCombined,
  Compass,
  Link2,
  MessageSquare,
  NotebookPen,
  Radar,
  Ruler,
  Target,
  type LucideIcon,
} from "lucide-react";

const ResearchWorkspace = lazy(() => import("./components/ResearchWorkspace"));
const PriceActionMethods = lazy(() => import("./components/PriceActionMethods"));
const MarketsPage = lazy(() => import("./components/MarketsPage"));
const TradePlanPage = lazy(() => import("./components/TradePlanPage"));
const JournalPage = lazy(() => import("./components/JournalPage"));
const ResearchWatchPage = lazy(() => import("./components/ResearchWatchPage"));
const StrategiesPage = lazy(() => import("./features/strategies/StrategiesPage"));
const StrategyLibraryPage = lazy(() => import("./features/strategies/StrategyLibraryPage"));
const StrategyPage = lazy(() => import("./features/strategies/StrategyPage"));

// What a route needs from App to render; the desk node stays in App because it shares the desk's state.
export interface RouteContext {
  theme: "light" | "dark";
  lang: Lang;
  t: (key: string) => string;
  desk: ReactNode;
  journalOwner: string;
  authenticated: boolean;
  onSignIn: () => void;
}

export interface AppRoute {
  path: string;
  element: (context: RouteContext) => ReactNode;
  title: (lang?: Lang) => string;
  icon: LucideIcon;
  // The sidebar lists a route that has `nav`: "main" on top, "more" in the quieter group (also the 更多 sheet), "bottom" at the foot.
  // `label` is the sidebar's visible text when it differs from the title; the title stays the link's accessible name,
  // the page title and the palette entry.
  nav?: { section: "main" | "more" | "bottom"; label?: (lang?: Lang) => string; badge?: (lang?: Lang) => string };
  palette?: boolean;
  layout: "research" | "desk";
}

// Research lived at `/` before; saved-result and draft links written then carry these params (MarketsPage reads only `tab`).
const RESEARCH_PARAMS = ["r", "question", "symbol"];
export const isLegacyResearchSearch = (search: string) => {
  const params = new URLSearchParams(search);
  return RESEARCH_PARAMS.some((name) => params.has(name));
};

function MarketsHome({ t, theme, lang }: RouteContext) {
  const { search, hash } = useLocation();
  if (!isLegacyResearchSearch(search)) return <MarketsPage t={t} theme={theme} lang={lang} />;
  const params = new URLSearchParams(search);
  params.delete("agent");
  return <Navigate to={{ pathname: "/research", search: `?${params}`, hash }} replace />;
}

function LegacyWatch({ tab }: { tab: "agent" | "disclosures" }) {
  const { search, hash } = useLocation();
  const params = new URLSearchParams(search);
  params.set("tab", tab);
  return <Navigate to={{ pathname: "/watch", search: `?${params}`, hash }} replace />;
}

// The Scan table lived at /strategies (#245): a link written then carries its ?date and lands on the Scan.
function StrategiesHome({ authenticated, onSignIn }: RouteContext) {
  const { search, hash } = useLocation();
  if (new URLSearchParams(search).has("date")) return <Navigate to={{ pathname: "/strategies/scan", search, hash }} replace />;
  return <StrategyLibraryPage authenticated={authenticated} onSignIn={onSignIn} />;
}

export const ROUTES: AppRoute[] = [
  { path: "/", element: (context) => <MarketsHome {...context} />, title: (lang) => ui("市场", "Markets", lang), icon: Compass, nav: { section: "main" }, layout: "research" },
  { path: "/strategies", element: (context) => <StrategiesHome {...context} />, title: (lang) => ui("策略", "Strategies", lang), icon: Target, nav: { section: "main" }, layout: "research" },
  { path: "/strategies/scan", element: ({ authenticated, onSignIn }) => <StrategiesPage authenticated={authenticated} onSignIn={onSignIn} />, title: (lang) => ui("中短线 Scan", "Swing scan", lang), icon: Target, layout: "research" },
  { path: "/strategies/:slug", element: ({ authenticated, onSignIn }) => <StrategyPage authenticated={authenticated} onSignIn={onSignIn} />, title: (lang) => ui("策略", "Strategies", lang), icon: Target, layout: "research" },
  { path: "/research", element: () => <ResearchWorkspace view="research" />, title: (lang) => ui("市场研究", "Market research", lang), icon: MessageSquare, nav: { section: "more", label: (lang) => ui("研究", "Research", lang) }, palette: true, layout: "research" },
  { path: "/plan", element: ({ journalOwner }) => <TradePlanPage key={journalOwner} />, title: (lang) => ui("交易计划", "Trade plan", lang), icon: Ruler, nav: { section: "more" }, palette: true, layout: "research" },
  { path: "/watch", element: () => <ResearchWatchPage />, title: (lang) => ui("研究观察", "Research watch", lang), icon: Radar, nav: { section: "main", label: (lang) => ui("研究观察", "Watch", lang) }, layout: "research" },
  { path: "/disclosures", element: () => <LegacyWatch tab="disclosures" />, title: (lang) => ui("披露研究", "Disclosures", lang), icon: Radar, layout: "research" },
  { path: "/agent-watch", element: () => <LegacyWatch tab="agent" />, title: (lang) => ui("Agent 观察", "Agent Watch", lang), icon: Radar, layout: "research" },
  { path: "/desk", element: ({ desk }) => desk, title: (lang) => ui("交易台", "Trading desk", lang), icon: ChartNoAxesCombined, nav: { section: "main" }, palette: true, layout: "desk" },
  {
    path: "/journal",
    element: ({ lang, journalOwner, authenticated, onSignIn }) => <JournalPage key={journalOwner} lang={lang} authenticated={authenticated} onSignIn={onSignIn} />,
    title: (lang) => ui("交易复盘", "Journal", lang),
    icon: NotebookPen,
    nav: { section: "more" },
    palette: true,
    layout: "research",
  },
  { path: "/connections", element: () => <ResearchWorkspace view="connections" />, title: (lang) => ui("连接中心", "Connections", lang), icon: Link2, nav: { section: "bottom" }, layout: "research" },
  { path: "/methods/price-action", element: () => <PriceActionMethods />, title: (lang) => ui("价格行为", "Price action", lang), icon: Activity, palette: true, layout: "research" },
];

// Sidebar order, top to bottom; the palette keeps the table order above.
const NAV_ORDER = ["/", "/desk", "/watch", "/strategies", "/research", "/plan", "/journal", "/connections"];
export const navRoutes = (section: "main" | "more" | "bottom") =>
  NAV_ORDER.map((path) => ROUTES.find((route) => route.path === path)!).filter((route) => route.nav?.section === section);

// An exact path wins; a `:param` segment matches any one segment (`/strategies/scan` is its own route before `/strategies/:slug`).
export const routeFor = (pathname: string) =>
  ROUTES.find((route) => route.path === pathname) ??
  ROUTES.find((route) => route.path.includes(":") && new RegExp(`^${route.path.replace(/:\w+/g, "[^/]+")}$`).test(pathname));
