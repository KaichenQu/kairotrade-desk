import { Capacitor } from "@capacitor/core";
import {
  lazy,
  Suspense,
  useState,
  useEffect,
  useCallback,
  useRef,
  type ComponentProps,
} from "react";
import {
  Navigate,
  Routes,
  Route,
  useLocation,
  useNavigate,
  useSearchParams,
} from "react-router-dom";
import { NotebookPen } from "lucide-react";
import { MarketColorProvider } from "./contexts/MarketColorContext";
import { ThemeProvider, useTheme } from "./contexts/ThemeContext";
import { CreditsProvider, useCredits } from "./contexts/CreditsContext";
import { t, setLang, getLang, ui, Lang } from "./i18n";
import { supabase, supabaseEnabled } from "./lib/supabase";
import { useAuthConfiguration } from "./lib/useAuthConfiguration";
import { loadUserSettings, updateUserSettings } from "./lib/supabaseHelpers";
import AppErrorBoundary from "./components/AppErrorBoundary";
import WorkspaceShell from "./shell/WorkspaceShell";
import { ROUTES, routeFor, type RouteContext } from "./routes";
import type { Session } from "@supabase/auth-js";
import { completeAuthCallback, friendlyAuthError, isNativeAuthCallback, rememberAuthReturn, safeAuthReturn, signOut } from "./lib/auth";
import { requireAccount, setAccountAccess } from "./lib/accountAccess";
import {
  clearSessionSecrets,
  setPrivateStorageOwner,
} from "./lib/privateStorage";
import { StateLine } from "./components/ui/StateLine";
import { KEYS, readRaw, writeRaw } from "./lib/storage";
import { WORDS } from "./features/desk/structures/words";
import { OverlayPresence } from "./components/ui/OverlayPresence";
import { RouteMotionRouter, RouteReady } from "./lib/routeMotion";

const LivePane = lazy(() => import("./components/LivePane"));
const ScreenshotPane = lazy(() => import("./components/ScreenshotPane"));
const Footer = lazy(() => import("./components/Footer"));
const TopUpModal = lazy(() => import("./components/TopUpModal"));
const LoginPage = lazy(() => import("./components/LoginPage"));
const AuthCallback = lazy(() => import("./components/AuthCallback"));
const OutOfCreditsModal = lazy(() => import("./components/OutOfCreditsModal"));

type Tab = "live" | "shot";

function AppInner({ onRouteReady }: { onRouteReady: ComponentProps<typeof RouteReady>["onReady"] }) {
  const { theme, toggle, setTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();
  const isResearchView = routeFor(location.pathname)?.layout === "research";
  const [searchParams, setSearchParams] = useSearchParams();
  const activeTab: Tab = searchParams.get("tab") === "shot" ? "shot" : "live";
  const [lang, setAppLang] = useState<Lang>(getLang);
  const handleLanguageChange = (next: Lang) => {
    setLang(next);
    setAppLang(next);
  };
  useEffect(() => {
    document.documentElement.lang = lang === "en" ? "en" : "zh-CN";
  }, [lang]);
  // The shell sets the title for its own routes; these two render outside it.
  useEffect(() => {
    if (location.pathname === "/login") document.title = `${ui("登录", "Sign in")} · KairoTrade`;
    else if (location.pathname === "/auth/callback") document.title = `${ui("验证登录", "Verifying sign-in")} · KairoTrade`;
  }, [location.pathname, lang]);
  const authConfig = useAuthConfiguration();
  const authClient = supabase;
  const [authReady, setAuthReady] = useState(!supabaseEnabled);
  const [authed, setAuthed] = useState(false);
  const [privateScope, setPrivateScope] = useState(() => {
    setAccountAccess(false, !supabaseEnabled && import.meta.env.DEV);
    return !supabaseEnabled
      ? setPrivateStorageOwner(null, import.meta.env.DEV)
      : "pending";
  });
  const privateOwner = useRef(privateScope);
  const authStarted = useRef(supabaseEnabled);
  // /api/config answered late and enabled sign-in after the guest workspace was shown: resolve the stored session now.
  useEffect(() => {
    if (!supabaseEnabled || authStarted.current) return;
    authStarted.current = true;
    setAuthReady(false);
    setPrivateScope("pending");
  }, [authConfig]);
  const [userEmail, setUserEmail] = useState<string | undefined>();
  const [useTradeNotes, setUseTradeNotes] = useState(false);
  const [patterns, setPatterns] = useState(false);
  const [shortOn, setShortOn] = useState(false);
  // 空头 is remembered per owner, so it is read again whenever the storage owner changes.
  useEffect(() => { setShortOn(readRaw(KEYS.deskShort) === "1"); }, [privateScope]);
  const [journalPending, setJournalPending] = useState(false);
  const [notesReady, setNotesReady] = useState(false);
  const [notesError, setNotesError] = useState("");

  const [liveExchange, setLiveExchange] = useState("CME_MINI");
  const [liveConnected, setLiveConnected] = useState(false);
  const {
    showTopUp,
    setShowTopUp,
    refresh: refreshCredits,
    oocState,
    dismissOutOfCredits,
  } = useCredits();

  const settingsOwner = useRef<string | null>(null);
  const settingsRequest = useRef(0);

  const applyPrivateOwner = useCallback(
    (userId: string | null, preview = false) => {
      setAccountAccess(Boolean(userId), preview);
      const scope = setPrivateStorageOwner(userId, preview);
      if (privateOwner.current !== scope) {
        privateOwner.current = scope;
        setLiveConnected(false);
        setUseTradeNotes(false);
        setNotesReady(false);
        setNotesError("");
        setJournalPending(false);
        setShowTopUp(false);
        dismissOutOfCredits();
      }
      setPrivateScope(scope);
    },
    [setShowTopUp, dismissOutOfCredits],
  );

  const signInTo = useCallback((target: string, replace = false) => {
    const next = safeAuthReturn(target);
    rememberAuthReturn(next);
    navigate(`/login?next=${encodeURIComponent(next)}`, { replace });
  }, [navigate]);
  const signIn = useCallback(
    () => signInTo(`${location.pathname}${location.search}${location.hash}`),
    [signInTo, location.pathname, location.search, location.hash],
  );
  // Dev preview has no Supabase, so /login could only say "not configured": explain inline instead.
  const [previewNotice, setPreviewNotice] = useState(false);
  useEffect(() => {
    if (!previewNotice) return;
    const timer = setTimeout(() => setPreviewNotice(false), 4000);
    return () => clearTimeout(timer);
  }, [previewNotice]);

  // Load user settings from Supabase and apply locally
  const applyUserSettings = useCallback(async (userId: string) => {
    const request = ++settingsRequest.current;
    setNotesReady(false);
    setNotesError("");
    const settings = await loadUserSettings(userId);
    if (settingsOwner.current !== userId || request !== settingsRequest.current) return;
    if (settings.error)
      setNotesError(ui("交易笔记设置读取失败，请刷新后重试", "Could not load the trade-notes setting. Refresh to retry."));
    else {
      setUseTradeNotes(settings.use_trade_notes ?? false);
      setNotesReady(true);
    }
  }, []);

  // Every sign-in and sign-out path lands here; a token refresh for the same user does not reload user_settings.
  const applySession = useCallback((session: Session | null) => {
    setAuthReady(true);
    if (session) {
      applyPrivateOwner(session.user.id);
      setUserEmail(session.user.email || "");
      setAuthed(true);
      if (settingsOwner.current === session.user.id) return;
      settingsOwner.current = session.user.id;
      void applyUserSettings(session.user.id);
      return;
    }
    applyPrivateOwner(null);
    clearSessionSecrets();
    settingsOwner.current = null;
    settingsRequest.current++;
    setAuthed(false);
    setUserEmail(undefined);
    setUseTradeNotes(false);
    setNotesReady(false);
  }, [applyUserSettings, applyPrivateOwner]);

  // With a session, this event means a 401 survived apiOrigin's one refresh: the server rejects the session. Drop it on
  // this device and replace the page with /login; otherwise /login sends a still-"authed" client back and loops.
  // A burst of 401s from parallel requests signs out and navigates once; /login itself never redirects.
  const signingOut = useRef(false);
  const signInRequired = useCallback((event?: Event) => {
    if (!supabaseEnabled && import.meta.env.DEV) {
      setPreviewNotice(true);
      return;
    }
    if (signingOut.current || window.location.pathname === "/login") return;
    const target = (event as CustomEvent<{ next?: string }> | undefined)?.detail?.next
      || `${window.location.pathname}${window.location.search}${window.location.hash}`;
    if (!authed || !supabase) {
      signInTo(target);
      return;
    }
    signingOut.current = true;
    void signOut(supabase.auth, true).finally(() => {
      applySession(null);
      signInTo(target, true);
      signingOut.current = false;
    });
  }, [authed, applySession, signInTo]);
  useEffect(() => {
    window.addEventListener("kairo:sign-in-required", signInRequired);
    return () => window.removeEventListener("kairo:sign-in-required", signInRequired);
  }, [signInRequired]);

  // Supabase auth session listener
  useEffect(() => {
    if (!supabase) return;
    let active = true;
    let authChanged = false;
    supabase.auth
      .getSession()
      .then(({ data: { session } }) => {
        if (active && !authChanged) applySession(session);
      })
      .catch(() => {
        if (active && !authChanged) applySession(null);
      });
    const {
      data: { subscription },
    } = supabase.auth.onAuthStateChange((_event, session) => {
      if (!active) return;
      authChanged = true;
      applySession(session);
    });
    return () => {
      active = false;
      subscription.unsubscribe();
    };
  }, [applySession, authClient]);

  // Listen before checking the launch URL so warm and cold starts share one exchange.
  useEffect(() => {
    if (!supabase) return;
    let disposed = false;
    let cleanup: (() => void) | undefined;
    const handleUrl = async (url: string) => {
      if (disposed || !isNativeAuthCallback(url)) return;
      try {
        const result = await completeAuthCallback(url);
        if (!disposed) navigate(
          result.recovery ? "/auth/callback?recovery=1" : result.next,
          { replace: true },
        );
      } catch (error) {
        if (!disposed) navigate("/login", { replace: true, state: { authError: friendlyAuthError(error) } });
      } finally {
        const { Browser } = await import("@capacitor/browser");
        await Browser.close().catch(() => {});
      }
    };
    (async () => {
      if (!Capacitor.isNativePlatform() || disposed) return;
      const { App: CapApp } = await import("@capacitor/app");
      if (disposed) return;
      const listener = await CapApp.addListener("appUrlOpen", ({ url }) => { void handleUrl(url); });
      if (disposed) { await listener.remove(); return; }
      cleanup = () => { void listener.remove(); };
      const launch = await CapApp.getLaunchUrl();
      if (launch?.url) await handleUrl(launch.url);
    })().catch(() => {});
    return () => { disposed = true; cleanup?.(); };
  }, [navigate]);

  // Persist the trade-notes-in-chat toggle to user_settings
  const handleJournalToggle = useCallback(
    async (val: boolean) => {
      if (!requireAccount()) return;
      if (journalPending) return;
      const owner = settingsOwner.current;
      const failed = () => {
        setUseTradeNotes(!val);
        setNotesError(ui("交易笔记设置保存失败，已恢复原状态", "Could not save the trade-notes setting; it was restored."));
      };
      setJournalPending(true);
      setNotesError("");
      setUseTradeNotes(val);
      try {
        if (!supabase) return;
        const {
          data: { user },
        } = await supabase.auth.getUser();
        if (settingsOwner.current !== owner) return;
        if (!user || user.id !== owner) {
          failed();
          return;
        }
        await updateUserSettings(user.id, { use_trade_notes: val });
      } catch {
        if (settingsOwner.current === owner) failed();
      } finally {
        if (settingsOwner.current === owner) setJournalPending(false);
      }
    },
    [journalPending],
  );

  // Refresh credits when user returns from Stripe checkout (?credits=success)
  useEffect(() => {
    if (searchParams.has("credits")) {
      refreshCredits();
      setShowTopUp(false);
      // Drop only the Stripe marker so params we do not own (tab) survive, and do not add an entry.
      setSearchParams((current) => {
        const next = new URLSearchParams(current);
        next.delete("credits");
        return next;
      }, { replace: true });
    }
  }, [refreshCredits, setShowTopUp, searchParams, setSearchParams]);

  // React Router commits location in a transition, so a fast repeat click can still see the old
  // activeTab and push a duplicate entry; compare against the URL that is already committed.
  const handleTabChange = useCallback((tab: Tab) => {
    const next = new URLSearchParams(window.location.search);
    if ((next.get("tab") === "shot" ? "shot" : "live") === tab) return;
    if (tab === "shot") next.set("tab", "shot");
    else next.delete("tab");
    setSearchParams(next);
  }, [setSearchParams]);

  const tFn = useCallback(
    (key: string) => t(key as Parameters<typeof t>[0]),
    [lang],
  );

  const finishAuth = (path: string) => {
    navigate(path, { replace: true });
  };
  // Sign-in screens and the boot wait share one full-window frame, so a lazy chunk never shows a blank page.
  const boot = (
    <div className="workspace-boot">
      <StateLine kind="loading">{ui("正在加载工作台…", "Loading workspace…")}</StateLine>
    </div>
  );
  if (location.pathname === "/auth/callback")
    return <Suspense fallback={boot}><AuthCallback onComplete={finishAuth} /></Suspense>;
  if (location.pathname === "/login" && authed)
    return (
      <Navigate
        to={safeAuthReturn(new URLSearchParams(location.search).get("next"))}
        replace
      />
    );
  if (location.pathname === "/login")
    return (
      <Suspense fallback={boot}><LoginPage
        onComplete={finishAuth}
        onLanguageChange={handleLanguageChange}
        onBypass={
          import.meta.env.DEV
            ? () => {
                applyPrivateOwner(null, true);
                navigate("/", { replace: true });
              }
            : undefined
        }
      /></Suspense>
    );

  if (!authReady) return boot;

  // The capsule: 形态 and the notes toggle over the chart; 截图分析 (opened from the chart's right-click menu) gets the way back.
  // data-overlay-ok: the capsule shares the desk's grid area and floats over the chart's top-right by design (layout guard).
  const deskInstrumentBar = (
    <div className="instrumentbar" data-overlay-ok>
      {activeTab === "shot" ? (
        <nav className="mode-switch" aria-label={ui("交易页视图", "Desk views")}>
          <button className="mode-btn" data-tab="live" onClick={() => handleTabChange("live")}>
            {tFn("tabLive")}
          </button>
        </nav>
      ) : (
        <div className="mode-switch">
          <button
            className={`mode-btn desk-patterns-toggle${patterns ? " active" : ""}`}
            aria-pressed={patterns}
            onClick={() => setPatterns(!patterns)}
          >
            {WORDS.toggle()}
          </button>
          {patterns && (
            <button
              className={`mode-btn desk-short-toggle${shortOn ? " active" : ""}`}
              aria-pressed={shortOn}
              onClick={() => { setShortOn(!shortOn); writeRaw(KEYS.deskShort, shortOn ? "0" : "1"); }}
            >
              {WORDS.shortSide()}
            </button>
          )}
        </div>
      )}
      {activeTab === "live" && (
        <>
          <button
            className={`desk-notes-toggle${useTradeNotes ? " active" : ""}`}
            aria-pressed={useTradeNotes}
            aria-label={ui("参考交易笔记", "Use trade notes")}
            disabled={journalPending || (authed && !notesReady)}
            onClick={() => void handleJournalToggle(!useTradeNotes)}
            title={
              authed
                ? ui(
                    "分析时参考已保存的交易笔记",
                    "Include saved trade notes in analysis",
                  )
                : ui("登录后可使用交易笔记", "Sign in to use trade notes")
            }
          >
            <NotebookPen size={15} />
            <span>{ui("参考交易笔记", "Use trade notes")}</span>
          </button>
          {notesError && (
            <span className="desk-notes-error" role="alert">
              {notesError}
            </span>
          )}
        </>
      )}
    </div>
  );

  const deskMain = (
    <main>
      <Suspense fallback={<StateLine kind="loading" routeLoading={location.pathname}>{ui("正在加载视图…", "Loading view…")}</StateLine>}>
        <section
          className={`pane${activeTab === "live" ? " active" : ""}`}
          id="pane-live-wrap"
          style={{ flexDirection: "column" }}
        >
          {/* Each desk tab has its own boundary, so a chart crash leaves screenshot analysis usable. */}
          <AppErrorBoundary resetKey={activeTab}>
            <LivePane
              useTradeNotes={useTradeNotes}
              patterns={patterns}
              shortOn={shortOn}
              onScreenshot={() => handleTabChange("shot")}
              active={activeTab === "live"}
              onConnChange={setLiveConnected}
              onExchangeChange={setLiveExchange}
            />
          </AppErrorBoundary>
        </section>
        <section
          className={`pane${activeTab === "shot" ? " active" : ""}`}
          id="pane-shot"
          style={{ flexDirection: "row" }}
        >
          {activeTab === "shot" && (
            <div className="desk-grid desk-grid-single">
              <section className="screenshot-panel surface">
                <AppErrorBoundary resetKey={activeTab}>
                  <ScreenshotPane t={tFn} lang={lang} />
                </AppErrorBoundary>
              </section>
            </div>
          )}
        </section>
        <RouteReady onReady={onRouteReady} />
      </Suspense>
    </main>
  );

  const routeContext: RouteContext = {
    theme,
    lang,
    t: tFn,
    desk: <>{deskInstrumentBar}{deskMain}</>,
    journalOwner: settingsOwner.current || "guest",
    authenticated: Boolean(supabase && settingsOwner.current),
    onSignIn: () => signInRequired(),
  };

  return (
    <>
      <WorkspaceShell
        key={`workspace-${privateScope}`}
        theme={theme}
        onThemeToggle={toggle}
        userEmail={userEmail}
        lang={lang}
        onLanguageChange={handleLanguageChange}
        onThemeChange={setTheme}
        onSignIn={signIn}
        onSignOut={
          supabase
            ? async () => {
                try {
                  await signOut(supabase!.auth);
                } finally {
                  applySession(null);
                  navigate("/login", { replace: true });
                }
              }
            : undefined
        }
        notices={[
          ...(authConfig?.reason === "configuration_unavailable" ? [ui("登录服务暂时不可用", "Sign-in is temporarily unavailable")] : []),
        ]}
        toast={previewNotice ? ui("预览模式不支持此功能", "Not available in preview") : undefined}
      >
        <Suspense fallback={<StateLine kind="loading" routeLoading={location.pathname}>{ui("正在加载工作台…", "Loading workspace…")}</StateLine>}>
          <div
            tabIndex={-1}
            className={`route-view ${
              isResearchView
                ? "workspace-research-route"
                : `workspace-legacy${location.pathname === "/desk" ? " workspace-desk-route" : ""}`
            }`}
          >
            <AppErrorBoundary resetKey={location.pathname}>
            <Routes>
              {ROUTES.map((route) => (
                <Route
                  key={route.path}
                  path={route.path}
                  element={<AppErrorBoundary resetKey={location.pathname}>{route.element(routeContext)}</AppErrorBoundary>}
                />
              ))}
              <Route
                path="/portfolio"
                element={<Navigate to="/desk" replace />}
              />
              <Route path="/agents" element={<Navigate to={{ pathname: "/", search: location.search, hash: location.hash }} replace />} />
              <Route path="/markets" element={<Navigate to={{ pathname: "/", search: location.search, hash: location.hash }} replace />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
            </AppErrorBoundary>
            {location.pathname !== "/desk" && <RouteReady onReady={onRouteReady} />}
            {!isResearchView && (
              <Footer
                connected={liveConnected}
                exchange={liveExchange}
              />
            )}
          </div>
        </Suspense>
      </WorkspaceShell>
      <OverlayPresence key={`out-of-credits-${privateScope}`}>{oocState && (
        <Suspense fallback={null}>
          <OutOfCreditsModal
            balance={oocState.balance}
            need={oocState.need}
            balanceUnits={oocState.balanceUnits}
            needUnits={oocState.needUnits}
            onClose={dismissOutOfCredits}
            t={tFn}
          />
        </Suspense>
      )}</OverlayPresence>
      {authed && <OverlayPresence key={`plans-${privateScope}`}>{showTopUp && (
        <Suspense fallback={null}><TopUpModal onClose={() => setShowTopUp(false)} t={tFn} /></Suspense>
      )}</OverlayPresence>}
    </>
  );
}

export default function App() {
  return (
    <RouteMotionRouter>{onRouteReady => (
      <ThemeProvider>
        <MarketColorProvider>
          <CreditsProvider>
            <AppInner onRouteReady={onRouteReady} />
          </CreditsProvider>
        </MarketColorProvider>
      </ThemeProvider>
    )}</RouteMotionRouter>
  );
}
